package main

// =============================================================================
// ESSENTIAL PROCESS:
// Low-level X.509 certificate, SAN construction, CA loading, serial generation,
// and PEM file persistence helpers for config-tool tlsgen.
//
// DATA FLOW:
// 1. Input: Service slug, SAN host lists, CA directory path, and DER byte slices.
// 2. Logic: Validates service slugs, loads Fleet Root CA PEMs, builds SAN lists,
//    computes Subject Key Identifiers, and writes permissioned PEM files.
// 3. Output: Parsed *x509.Certificate/*rsa.PrivateKey, SAN slices, and PEM files.
//
// KEY PARAMETERS:
// - serviceName: Lowercase fleet service slug validated against reserved names.
// - extraHosts: Additional comma-separated DNS names or IP addresses for SANs.
// =============================================================================

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// -----------------------------------------------------------------------------

func validateSPIFFESegment(label, val string) error {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return fmt.Errorf("%s must not be empty", label)
	}
	if strings.Contains(trimmed, "..") || strings.ContainsAny(trimmed, "/\\?# \t\r\n") {
		return fmt.Errorf("invalid %s %q: contains forbidden URI characters", label, val)
	}
	return nil
}

// -----------------------------------------------------------------------------

func buildSPIFFEURI(brainID, serviceName, nodeID string) (*url.URL, error) {
	if err := validateServiceName(serviceName); err != nil {
		return nil, err
	}
	brain := strings.TrimSpace(brainID)
	if brain == "" {
		brain = "obsidian-brain"
	}
	if err := validateSPIFFESegment("brain", brain); err != nil {
		return nil, err
	}
	node := strings.TrimSpace(nodeID)
	if node == "" {
		node = "local"
	}
	if err := validateSPIFFESegment("node", node); err != nil {
		return nil, err
	}

	serviceSlug := strings.ReplaceAll(strings.TrimSpace(serviceName), "_", "-")
	rawURI := fmt.Sprintf("spiffe://bastien-antigravity/ns/%s/sa/%s/node/%s", brain, serviceSlug, node)
	parsed, err := url.Parse(rawURI)
	if err != nil {
		return nil, fmt.Errorf("failed to build SPIFFE URI %q: %w", rawURI, err)
	}
	return parsed, nil
}

// -----------------------------------------------------------------------------

func validateServiceName(serviceName string) error {
	if serviceName == "" {
		return fmt.Errorf("service name must not be empty")
	}
	if serviceName == "ca" {
		return fmt.Errorf("service name 'ca' is reserved for the Fleet Root CA")
	}
	for _, r := range serviceName {
		isLower := r >= 'a' && r <= 'z'
		isDigit := r >= '0' && r <= '9'
		isSep := r == '-' || r == '_'
		if !isLower && !isDigit && !isSep {
			return fmt.Errorf("invalid service name %q: must contain only lowercase alphanumeric characters, '-' or '_'", serviceName)
		}
	}
	return nil
}

// -----------------------------------------------------------------------------

func loadFleetCA(dir string) (*x509.Certificate, *rsa.PrivateKey, error) {
	caCertPath := filepath.Join(dir, "ca.crt")
	caKeyPath := filepath.Join(dir, "ca.key")

	certPEM, err := os.ReadFile(caCertPath)
	if err != nil {
		return nil, nil, fmt.Errorf("missing or unreadable Fleet Root CA cert %s: %w", caCertPath, err)
	}
	certBlock, _ := pem.Decode(certPEM)
	if certBlock == nil || certBlock.Type != "CERTIFICATE" {
		return nil, nil, fmt.Errorf("invalid PEM block in %s", caCertPath)
	}
	caCert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to parse CA certificate %s: %w", caCertPath, err)
	}

	keyPEM, err := os.ReadFile(caKeyPath)
	if err != nil {
		return nil, nil, fmt.Errorf("missing or unreadable Fleet Root CA key %s: %w", caKeyPath, err)
	}
	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil {
		return nil, nil, fmt.Errorf("invalid PEM block in %s", caKeyPath)
	}

	var caKey *rsa.PrivateKey
	switch keyBlock.Type {
	case "RSA PRIVATE KEY":
		caKey, err = x509.ParsePKCS1PrivateKey(keyBlock.Bytes)
	case "PRIVATE KEY":
		parsed, parseErr := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
		err = parseErr
		if err == nil {
			var ok bool
			caKey, ok = parsed.(*rsa.PrivateKey)
			if !ok {
				err = fmt.Errorf("CA private key is not RSA")
			}
		}
	default:
		err = fmt.Errorf("unexpected PEM key type %q", keyBlock.Type)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("failed to parse CA private key %s: %w", caKeyPath, err)
	}

	return caCert, caKey, nil
}

// -----------------------------------------------------------------------------

func buildSANs(serviceName string, extraHosts []string) ([]string, []net.IP) {
	var dnsNames []string
	var ipAddrs []net.IP
	seenDNS := make(map[string]struct{})
	seenIP := make(map[string]struct{})

	addDNS := func(name string) {
		if name == "" {
			return
		}
		if _, ok := seenDNS[name]; ok {
			return
		}
		seenDNS[name] = struct{}{}
		dnsNames = append(dnsNames, name)
	}

	addIP := func(ip net.IP) {
		if ip == nil {
			return
		}
		key := ip.String()
		if _, ok := seenIP[key]; ok {
			return
		}
		seenIP[key] = struct{}{}
		ipAddrs = append(ipAddrs, ip)
	}

	addIP(net.ParseIP("127.0.0.1"))
	addIP(net.ParseIP("127.0.0.2"))
	addIP(net.ParseIP("::1"))

	addDNS("localhost")
	addDNS(serviceName)
	addDNS(strings.ReplaceAll(serviceName, "-", "_"))
	addDNS(strings.ReplaceAll(serviceName, "_", "-"))

	switch serviceName {
	case "nats-server":
		for _, alias := range []string{"nats", "nats-server-docker", "nats-server-prod", "nats-server-local"} {
			addDNS(alias)
		}
	case "timescale-db":
		for _, alias := range []string{"timescale_db", "rag-db", "rag-db-docker", "rag-db-prod", "rag-db-local"} {
			addDNS(alias)
		}
	}

	for _, raw := range extraHosts {
		for _, host := range splitHosts(raw) {
			if ip := net.ParseIP(host); ip != nil {
				addIP(ip)
			} else {
				addDNS(host)
			}
		}
	}

	return dnsNames, ipAddrs
}

// -----------------------------------------------------------------------------

func splitHosts(raw string) []string {
	var hosts []string
	for _, part := range strings.Split(raw, ",") {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			hosts = append(hosts, trimmed)
		}
	}
	return hosts
}

// -----------------------------------------------------------------------------

func randomSerialNumber() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to generate certificate serial number: %w", err)
	}
	if serial.Sign() == 0 {
		serial.SetInt64(1)
	}
	return serial, nil
}

// -----------------------------------------------------------------------------

func subjectKeyID(pub *rsa.PublicKey) []byte {
	sum := sha256.Sum256(x509.MarshalPKCS1PublicKey(pub))
	return sum[:20]
}

// -----------------------------------------------------------------------------

func writePEMFile(path, blockType string, derBytes []byte, perm os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return fmt.Errorf("failed to open %s for writing: %w", path, err)
	}
	defer func() {
		_ = f.Close()
	}()

	if err := pem.Encode(f, &pem.Block{Type: blockType, Bytes: derBytes}); err != nil {
		return fmt.Errorf("failed to encode PEM %s: %w", path, err)
	}
	if err := os.Chmod(path, perm); err != nil {
		return fmt.Errorf("failed to set permissions on %s: %w", path, err)
	}
	return nil
}

// -----------------------------------------------------------------------------

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// -----------------------------------------------------------------------------

func expandHomePrefix(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err == nil && home != "" {
			if path == "~" {
				return home
			}
			return filepath.Join(home, path[2:])
		}
	}
	return path
}
