package main

// cli:allow-print

// =============================================================================
// ESSENTIAL PROCESS:
// Fleet administrative utility for RSA-2048 keypair generation (legacy or per-service),
// plaintext token encryption into canonical ENC(...) format, and X.509 mTLS issuance.
//
// DATA FLOW:
// 1. Input: CLI subcommands ("keygen", "encrypt", "tlsgen", "help") and associated flags.
// 2. Logic: Uses crypto/rsa and x509 for keygen/tlsgen; invokes secret.Encrypt for tokens.
// 3. Output: Encrypted ENC(...) strings, per-service PEM keypairs, or mTLS certs on disk.
//
// KEY PARAMETERS:
// - --dir / --pub-dir: Destination directories for generated private/public PEM key files.
// - --service / --all / --force: Per-service RSA keypair generation controls.
// - --key / --token: Public key path and plaintext secret string for ENC(...) encryption.
// =============================================================================

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Bastien-Antigravity/distributed-config/src/secret"

	"github.com/spf13/pflag"
)

// -----------------------------------------------------------------------------

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	command := os.Args[1]
	switch command {
	case "keygen":
		handleKeygen()
	case "encrypt":
		handleEncrypt()
	case "tlsgen":
		handleTLSGen()
	case "help":
		printUsage()
	default:
		fmt.Printf("Unknown command: %s\n", command)
		printUsage()
		os.Exit(1)
	}
}

// -----------------------------------------------------------------------------

func printUsage() {
	fmt.Println("Usage: config-tool <command> [options]")
	fmt.Println("\nCommands:")
	fmt.Println("  keygen   Generate RSA-2048 key pair(s) (legacy or per-service)")
	fmt.Println("  encrypt  Encrypt a secret token using a public key")
	fmt.Println("  tlsgen   Generate Fleet Root CA and per-service mTLS certificates")
	fmt.Println("  help     Show this help message")
	fmt.Println("\nRun 'config-tool <command> --help' for more information on a command.")
}

// -----------------------------------------------------------------------------

func handleKeygen() {
	flags := pflag.NewFlagSet("keygen", pflag.ExitOnError)
	outputDir := flags.String("dir", ".", "Directory to save generated private .pem keys")
	pubDir := flags.String("pub-dir", "", "Optional separate directory for generated .pub keys (defaults to --dir)")
	service := flags.String("service", "", "Generate scoped <service>.pem and <service>.pub keypair")
	genAll := flags.Bool("all", false, "Generate scoped <service>.pem/.pub keypairs for all fleet services")
	force := flags.Bool("force", false, "Overwrite existing per-service keypair files")
	if err := flags.Parse(os.Args[2:]); err != nil {
		fmt.Printf("Error parsing flags: %v\n", err)
		os.Exit(1)
	}

	privOutDir := expandHomePrefix(strings.TrimSpace(*outputDir))
	pubOutDir := expandHomePrefix(strings.TrimSpace(*pubDir))
	if pubOutDir == "" {
		pubOutDir = privOutDir
	}
	svcName := strings.TrimSpace(*service)

	if !*genAll && svcName == "" {
		privPath, pubPath, err := generateRSAKeyPair(privOutDir)
		if err != nil {
			fmt.Printf("Error: %v\n", err)
			os.Exit(1)
		}

		fmt.Println("----------------------------------------------------------------")
		fmt.Println("RSA Key Pair Generated Successfully!")
		fmt.Printf(" - %s (KEEP THIS SECRET)\n", privPath)
		fmt.Printf(" - %s (Non-sensitive, used for encryption)\n", pubPath)
		fmt.Println("----------------------------------------------------------------")
		return
	}

	fmt.Println("----------------------------------------------------------------")
	if *genAll {
		for _, fleetSvc := range defaultFleetTLSServices {
			privPath, pubPath, created, err := generateServiceRSAKeyPair(privOutDir, pubOutDir, fleetSvc, *force)
			if err != nil {
				fmt.Printf("Error generating RSA keypair for %s: %v\n", fleetSvc, err)
				os.Exit(1)
			}
			printKeygenResult(fleetSvc, privPath, pubPath, created)
		}
	}
	if svcName != "" && (!*genAll || !slices.Contains(defaultFleetTLSServices, svcName)) {
		privPath, pubPath, created, err := generateServiceRSAKeyPair(privOutDir, pubOutDir, svcName, *force)
		if err != nil {
			fmt.Printf("Error generating RSA keypair for %s: %v\n", svcName, err)
			os.Exit(1)
		}
		printKeygenResult(svcName, privPath, pubPath, created)
	}
	fmt.Println("----------------------------------------------------------------")
}

// -----------------------------------------------------------------------------

func printKeygenResult(label, privPath, pubPath string, created bool) {
	status := "SKIPPED (already exists)"
	if created {
		status = "CREATED"
	}
	fmt.Printf("[%s] %s\n", label, status)
	fmt.Printf(" - priv: %s\n", privPath)
	fmt.Printf(" - pub:  %s\n", pubPath)
}

// -----------------------------------------------------------------------------

func generateServiceRSAKeyPair(privDir, pubDir, serviceName string, force bool) (privPath, pubPath string, created bool, err error) {
	if strings.TrimSpace(privDir) == "" {
		return "", "", false, fmt.Errorf("private key output directory must not be empty")
	}
	if err := validateServiceName(serviceName); err != nil {
		return "", "", false, err
	}
	if strings.TrimSpace(pubDir) == "" {
		pubDir = privDir
	}

	slug := strings.ReplaceAll(strings.TrimSpace(serviceName), "_", "-")
	if err := os.MkdirAll(privDir, 0755); err != nil {
		return "", "", false, fmt.Errorf("creating private key directory %s: %w", privDir, err)
	}
	if err := os.MkdirAll(pubDir, 0755); err != nil {
		return "", "", false, fmt.Errorf("creating public key directory %s: %w", pubDir, err)
	}

	privPath = filepath.Join(privDir, slug+".pem")
	pubPath = filepath.Join(pubDir, slug+".pub")

	privExists := fileExists(privPath)
	pubExists := fileExists(pubPath)
	if !force {
		if privExists && pubExists {
			return privPath, pubPath, false, nil
		}
		if privExists || pubExists {
			return "", "", false, fmt.Errorf("incomplete RSA keypair state for %s: pass --force to regenerate", slug)
		}
	}

	privKey, err := rsa.GenerateKey(rand.Reader, rsaKeyBits)
	if err != nil {
		return "", "", false, fmt.Errorf("generating RSA keypair for %s: %w", slug, err)
	}

	if err := writePEMFile(privPath, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(privKey), 0600); err != nil {
		return "", "", false, err
	}

	pubBytes, err := x509.MarshalPKIXPublicKey(&privKey.PublicKey)
	if err != nil {
		return "", "", false, fmt.Errorf("marshaling public key for %s: %w", slug, err)
	}
	if err := writePEMFile(pubPath, "PUBLIC KEY", pubBytes, 0644); err != nil {
		return "", "", false, err
	}

	return privPath, pubPath, true, nil
}

// -----------------------------------------------------------------------------

func generateRSAKeyPair(outputDir string) (privPath, pubPath string, err error) {
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return "", "", fmt.Errorf("creating directory: %w", err)
	}

	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", "", fmt.Errorf("generating key: %w", err)
	}

	privPath = filepath.Join(outputDir, "private.pem")
	privFile, err := os.OpenFile(privPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return "", "", fmt.Errorf("creating private.pem: %w", err)
	}
	defer func() {
		_ = privFile.Close()
	}()

	privPEM := &pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(privKey),
	}
	if err := pem.Encode(privFile, privPEM); err != nil {
		return "", "", fmt.Errorf("encoding private key: %w", err)
	}
	if err := os.Chmod(privPath, 0600); err != nil {
		return "", "", fmt.Errorf("setting permissions on private.pem: %w", err)
	}

	pubPath = filepath.Join(outputDir, "public.pem")
	pubFile, err := os.OpenFile(pubPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return "", "", fmt.Errorf("creating public.pem: %w", err)
	}
	defer func() {
		_ = pubFile.Close()
	}()

	pubBytes, err := x509.MarshalPKIXPublicKey(&privKey.PublicKey)
	if err != nil {
		return "", "", fmt.Errorf("marshaling public key: %w", err)
	}
	pubPEM := &pem.Block{
		Type:  "PUBLIC KEY",
		Bytes: pubBytes,
	}
	if err := pem.Encode(pubFile, pubPEM); err != nil {
		return "", "", fmt.Errorf("encoding public key: %w", err)
	}

	return privPath, pubPath, nil
}

// -----------------------------------------------------------------------------

func handleEncrypt() {
	flags := pflag.NewFlagSet("encrypt", pflag.ExitOnError)
	keyPath := flags.String("key", "", "Path to the RSA public key")
	token := flags.String("token", "", "The plaintext token to encrypt")
	if err := flags.Parse(os.Args[2:]); err != nil {
		fmt.Printf("Error parsing flags: %v\n", err)
		os.Exit(1)
	}

	if *keyPath == "" || *token == "" {
		fmt.Println("Error: --key and --token are mandatory.")
		flags.Usage()
		os.Exit(1)
	}

	pubKeyBytes, err := os.ReadFile(*keyPath)
	if err != nil {
		fmt.Printf("Error reading public key: %v\n", err)
		os.Exit(1)
	}

	encrypted, err := secret.Encrypt(*token, string(pubKeyBytes))
	if err != nil {
		fmt.Printf("Error: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("----------------------------------------------------------------")
	fmt.Println("Encrypted Token (Paste this into your config.yaml):")
	fmt.Println(encrypted)
	fmt.Println("----------------------------------------------------------------")
}
