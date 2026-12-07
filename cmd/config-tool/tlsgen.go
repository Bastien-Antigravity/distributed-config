package main

// cli:allow-print

// =============================================================================
// ESSENTIAL PROCESS:
// Pure-Go RSA-2048 X.509 Fleet Root CA and per-service leaf TLS certificate
// generator with zero external OpenSSL dependency.
//
// DATA FLOW:
// 1. Input: CLI flags (--dir, --ca, --service, --all, --hosts, --days, --force).
// 2. Logic: Generates distinct RSA-2048 keypairs, constructs X.509 CA and SAN-rich
//    leaf templates, signs leaf certificates with ca.crt/ca.key, and persists PEMs.
// 3. Output: PEM-encoded ca.crt/ca.key and <service>.crt/<service>.key files on disk.
//
// KEY PARAMETERS:
// - --dir: Output directory outside Git for TLS certificates and keys (mandatory).
// - --ca / --service / --all: Certificate generation target flags.
// - --hosts / --days / --force: Extra SANs, validity days, and overwrite toggle.
// =============================================================================

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/pflag"
)

// -----------------------------------------------------------------------------

const (
	defaultCADays   = 3650
	defaultLeafDays = 365
	rsaKeyBits      = 2048
)

var defaultFleetTLSServices = []string{
	"tele-remote",
	"config-server",
	"notif-server",
	"log-server",
	"watchdog-agent",
	"web-interface",
	"rag-engine",
	"squad-agent",
	"nats-server",
	"timescale-db",
}

// -----------------------------------------------------------------------------

func handleTLSGen() {
	flags := pflag.NewFlagSet("tlsgen", pflag.ExitOnError)
	dir := flags.String("dir", "", "Output directory outside Git for TLS certificates and keys (required)")
	caDir := flags.String("ca-dir", "", "Optional external Fleet Root CA directory (copies only ca.crt, never ca.key)")
	genCA := flags.Bool("ca", false, "Generate Fleet Root CA (ca.crt and ca.key)")
	service := flags.String("service", "", "Service name to generate a signed leaf cert/key for")
	genAll := flags.Bool("all", false, "Generate CA (if missing) and leaf certs/keys for all default fleet services")
	hosts := flags.String("hosts", "", "Comma-separated extra SAN IPs or DNS hostnames")
	node := flags.String("node", "local", "Node identifier embedded in SPIFFE URI SAN and host SANs")
	brain := flags.String("brain", "obsidian-brain", "Brain namespace embedded in SPIFFE URI SAN")
	days := flags.Int("days", 0, "Validity override in days (CA defaults to 3650, leaf defaults to 365)")
	force := flags.Bool("force", false, "Overwrite existing certificate and key files")

	if err := flags.Parse(os.Args[2:]); err != nil {
		fmt.Printf("Error parsing flags: %v\n", err)
		os.Exit(1)
	}

	outDir := strings.TrimSpace(*dir)
	svcName := strings.TrimSpace(*service)
	if outDir == "" || (!*genCA && svcName == "" && !*genAll) {
		fmt.Println("Error: --dir is required, and at least one of --ca, --service, or --all must be specified.")
		flags.Usage()
		os.Exit(1)
	}

	outDir = expandHomePrefix(outDir)
	effectiveCADir := strings.TrimSpace(*caDir)
	if effectiveCADir == "" {
		effectiveCADir = outDir
	} else {
		effectiveCADir = expandHomePrefix(effectiveCADir)
	}
	extraHosts := splitHosts(*hosts)

	fmt.Println("----------------------------------------------------------------")
	if *genAll || *genCA {
		certPath, keyPath, created, err := generateFleetCA(effectiveCADir, *days, *force)
		if err != nil {
			fmt.Printf("Error generating Fleet Root CA: %v\n", err)
			os.Exit(1)
		}
		printCertResult("ca", certPath, keyPath, created)
	}

	if *genAll {
		for _, fleetSvc := range defaultFleetTLSServices {
			certPath, keyPath, created, err := generateServiceCertWithOptions(outDir, effectiveCADir, fleetSvc, *brain, *node, extraHosts, *days, *force)
			if err != nil {
				fmt.Printf("Error generating certificate for %s: %v\n", fleetSvc, err)
				os.Exit(1)
			}
			printCertResult(fleetSvc, certPath, keyPath, created)
		}
	}

	if svcName != "" && (!*genAll || !slices.Contains(defaultFleetTLSServices, svcName)) {
		certPath, keyPath, created, err := generateServiceCertWithOptions(outDir, effectiveCADir, svcName, *brain, *node, extraHosts, *days, *force)
		if err != nil {
			fmt.Printf("Error generating certificate for %s: %v\n", svcName, err)
			os.Exit(1)
		}
		printCertResult(svcName, certPath, keyPath, created)
	}
	fmt.Println("----------------------------------------------------------------")
}

// -----------------------------------------------------------------------------

func generateFleetCA(dir string, days int, force bool) (certPath, keyPath string, created bool, err error) {
	if strings.TrimSpace(dir) == "" {
		return "", "", false, fmt.Errorf("output directory must not be empty")
	}
	if days <= 0 {
		days = defaultCADays
	}

	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", "", false, fmt.Errorf("failed to create TLS directory %s: %w", dir, err)
	}

	certPath = filepath.Join(dir, "ca.crt")
	keyPath = filepath.Join(dir, "ca.key")

	certExists := fileExists(certPath)
	keyExists := fileExists(keyPath)
	if !force {
		if certExists && keyExists {
			return certPath, keyPath, false, nil
		}
		if certExists || keyExists {
			return "", "", false, fmt.Errorf("incomplete CA state in %s: pass --force to regenerate", dir)
		}
	}

	privKey, err := rsa.GenerateKey(rand.Reader, rsaKeyBits)
	if err != nil {
		return "", "", false, fmt.Errorf("failed to generate CA RSA key: %w", err)
	}

	serial, err := randomSerialNumber()
	if err != nil {
		return "", "", false, err
	}

	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "Bastien-Antigravity Fleet Root CA",
			Organization: []string{"Bastien-Antigravity"},
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(time.Duration(days) * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		SubjectKeyId:          subjectKeyID(&privKey.PublicKey),
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &privKey.PublicKey, privKey)
	if err != nil {
		return "", "", false, fmt.Errorf("failed to create CA certificate: %w", err)
	}

	if err := writePEMFile(certPath, "CERTIFICATE", derBytes, 0644); err != nil {
		return "", "", false, err
	}
	if err := writePEMFile(keyPath, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(privKey), 0600); err != nil {
		return "", "", false, err
	}

	return certPath, keyPath, true, nil
}

// -----------------------------------------------------------------------------

func generateServiceCert(dir, serviceName string, extraHosts []string, days int, force bool) (certPath, keyPath string, created bool, err error) {
	return generateServiceCertWithOptions(dir, dir, serviceName, "obsidian-brain", "local", extraHosts, days, force)
}

// -----------------------------------------------------------------------------

func generateServiceCertWithOptions(outDir, caDir, serviceName, brainID, nodeID string, extraHosts []string, days int, force bool) (certPath, keyPath string, created bool, err error) {
	if strings.TrimSpace(outDir) == "" {
		return "", "", false, fmt.Errorf("output directory must not be empty")
	}
	if err := validateServiceName(serviceName); err != nil {
		return "", "", false, err
	}
	if days <= 0 {
		days = defaultLeafDays
	}

	effectiveCADir := strings.TrimSpace(caDir)
	if effectiveCADir == "" {
		effectiveCADir = outDir
	}

	spiffeURI, err := buildSPIFFEURI(brainID, serviceName, nodeID)
	if err != nil {
		return "", "", false, err
	}

	caCert, caKey, err := loadFleetCA(effectiveCADir)
	if err != nil {
		return "", "", false, err
	}

	if err := os.MkdirAll(outDir, 0755); err != nil {
		return "", "", false, fmt.Errorf("failed to create TLS output directory %s: %w", outDir, err)
	}

	if filepath.Clean(effectiveCADir) != filepath.Clean(outDir) {
		caCertBytes, readErr := os.ReadFile(filepath.Join(effectiveCADir, "ca.crt"))
		if readErr != nil {
			return "", "", false, fmt.Errorf("failed to read CA certificate from %s: %w", effectiveCADir, readErr)
		}
		dstCACert := filepath.Join(outDir, "ca.crt")
		if writeErr := os.WriteFile(dstCACert, caCertBytes, 0644); writeErr != nil {
			return "", "", false, fmt.Errorf("failed to copy ca.crt into %s: %w", outDir, writeErr)
		}
		if chmodErr := os.Chmod(dstCACert, 0644); chmodErr != nil {
			return "", "", false, fmt.Errorf("failed to set permissions on %s: %w", dstCACert, chmodErr)
		}
	}

	certPath = filepath.Join(outDir, serviceName+".crt")
	keyPath = filepath.Join(outDir, serviceName+".key")

	certExists := fileExists(certPath)
	keyExists := fileExists(keyPath)
	if !force {
		if certExists && keyExists {
			return certPath, keyPath, false, nil
		}
		if certExists || keyExists {
			return "", "", false, fmt.Errorf("incomplete certificate state for %s in %s: pass --force to regenerate", serviceName, outDir)
		}
	}

	leafKey, err := rsa.GenerateKey(rand.Reader, rsaKeyBits)
	if err != nil {
		return "", "", false, fmt.Errorf("failed to generate RSA key for %s: %w", serviceName, err)
	}

	serial, err := randomSerialNumber()
	if err != nil {
		return "", "", false, err
	}

	sanHosts := make([]string, 0, len(extraHosts)+1)
	sanHosts = append(sanHosts, extraHosts...)
	if trimmedNode := strings.TrimSpace(nodeID); trimmedNode != "" && trimmedNode != "local" {
		sanHosts = append(sanHosts, trimmedNode)
	}
	dnsNames, ipAddrs := buildSANs(serviceName, sanHosts)
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   serviceName,
			Organization: []string{"Bastien-Antigravity"},
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(time.Duration(days) * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
		DNSNames:              dnsNames,
		IPAddresses:           ipAddrs,
		URIs:                  []*url.URL{spiffeURI},
		SubjectKeyId:          subjectKeyID(&leafKey.PublicKey),
		AuthorityKeyId:        caCert.SubjectKeyId,
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		return "", "", false, fmt.Errorf("failed to sign certificate for %s: %w", serviceName, err)
	}

	if err := writePEMFile(certPath, "CERTIFICATE", derBytes, 0644); err != nil {
		return "", "", false, err
	}
	if err := writePEMFile(keyPath, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(leafKey), 0600); err != nil {
		return "", "", false, err
	}

	return certPath, keyPath, true, nil
}

// -----------------------------------------------------------------------------

func printCertResult(label, certPath, keyPath string, created bool) {
	status := "SKIPPED (already exists)"
	if created {
		status = "CREATED"
	}
	fmt.Printf("[%s] %s\n", label, status)
	fmt.Printf(" - cert: %s\n", certPath)
	fmt.Printf(" - key:  %s\n", keyPath)
}
