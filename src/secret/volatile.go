package secret

// =============================================================================
// ESSENTIAL PROCESS:
// Stateless, zero-persistence RSA-OAEP SHA-256 encryption, decryption, and
// ephemeral keypair generation operating strictly on volatile caller-supplied PEMs.
//
// DATA FLOW:
// 1. Input: Volatile plaintext or ENC(...) ciphertext and caller-provided PEM keys.
// 2. Logic: Parses PKIX/PKCS#1 public keys or PKCS#1/PKCS#8 private keys without
//    touching disk, environment variables, or the process-wide key cache.
// 3. Output: ENC(base64) ciphertext, decrypted plaintext, or ephemeral PEM keypairs.
//
// KEY PARAMETERS:
// - publicKeyPEM: Volatile PEM-encoded RSA public key (PUBLIC KEY or RSA PUBLIC KEY).
// - privateKeyPEM: Volatile PEM-encoded RSA private key (PRIVATE KEY or RSA PRIVATE KEY).
// - bits: RSA key modulus size (2048 or 4096; 0 defaults to 2048).
// =============================================================================

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"strings"
)

// -----------------------------------------------------------------------------

func zeroBytes(buf []byte) {
	for i := range buf {
		buf[i] = 0
	}
}

// -----------------------------------------------------------------------------

// ParsePublicKeyPEM parses a PEM-encoded RSA public key in PKIX or PKCS#1 format.
func ParsePublicKeyPEM(publicKeyPEM string) (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(publicKeyPEM)))
	if block == nil {
		return nil, fmt.Errorf("failed to parse PEM block containing public key")
	}

	if pub, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
		rsaPub, ok := pub.(*rsa.PublicKey)
		if !ok {
			return nil, fmt.Errorf("not an RSA public key")
		}
		return rsaPub, nil
	}

	if rsaPub, err := x509.ParsePKCS1PublicKey(block.Bytes); err == nil {
		return rsaPub, nil
	}

	return nil, fmt.Errorf("failed to parse RSA public key (expected PKIX PUBLIC KEY or PKCS#1 RSA PUBLIC KEY)")
}

// -----------------------------------------------------------------------------

// EncryptVolatile encrypts plaintext with the volatile publicKeyPEM using RSA-OAEP SHA-256
// and returns ENC(base64(ciphertext)) without touching disk, env, or any cache.
func EncryptVolatile(plaintext, publicKeyPEM string) (string, error) {
	rsaPub, err := ParsePublicKeyPEM(publicKeyPEM)
	if err != nil {
		return "", err
	}

	ptBytes := []byte(plaintext)
	defer zeroBytes(ptBytes)

	ciphertext, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, rsaPub, ptBytes, nil)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("ENC(%s)", base64.StdEncoding.EncodeToString(ciphertext)), nil
}

// -----------------------------------------------------------------------------

// DecryptWithPrivateKeyPEM decrypts an ENC(base64) or raw base64 ciphertext using
// the volatile privateKeyPEM without reading or mutating the process key cache.
func DecryptWithPrivateKeyPEM(ciphertext, privateKeyPEM string) (string, error) {
	privBytes := []byte(strings.TrimSpace(privateKeyPEM))
	defer zeroBytes(privBytes)

	priv, err := parsePrivateKeyPEM(privBytes)
	if err != nil {
		return "", err
	}

	trimmed := strings.TrimSpace(ciphertext)
	rawB64 := trimmed
	if strings.HasPrefix(trimmed, "ENC(") && strings.HasSuffix(trimmed, ")") {
		rawB64 = trimmed[4 : len(trimmed)-1]
	}

	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rawB64))
	if err != nil {
		return "", fmt.Errorf("invalid base64 ciphertext: %w", err)
	}
	defer zeroBytes(data)

	plaintext, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, priv, data, nil)
	if err != nil {
		return "", err
	}
	defer zeroBytes(plaintext)

	return string(plaintext), nil
}

// -----------------------------------------------------------------------------

// GenerateEphemeralKeyPairPEM generates a volatile RSA keypair in memory (2048 or 4096 bits)
// encoded as PKIX PUBLIC KEY and PKCS#8 PRIVATE KEY PEM strings without writing to disk.
func GenerateEphemeralKeyPairPEM(bits int) (publicKeyPEM, privateKeyPEM string, err error) {
	if bits == 0 {
		bits = 2048
	}
	if bits != 2048 && bits != 4096 {
		return "", "", fmt.Errorf("unsupported RSA key size %d: expected 2048 or 4096", bits)
	}

	privKey, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		return "", "", fmt.Errorf("failed to generate RSA keypair: %w", err)
	}

	pubDER, err := x509.MarshalPKIXPublicKey(&privKey.PublicKey)
	if err != nil {
		return "", "", fmt.Errorf("failed to marshal public key: %w", err)
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(privKey)
	if err != nil {
		return "", "", fmt.Errorf("failed to marshal private key: %w", err)
	}
	defer zeroBytes(privDER)

	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	privPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER})
	defer zeroBytes(privPEM)

	return string(pubPEM), string(privPEM), nil
}
