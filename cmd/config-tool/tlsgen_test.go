package main

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"testing"
	"time"

	"github.com/Bastien-Antigravity/distributed-config/src/secret"
)

func TestTLSGen_CAAndServiceLeafChain(t *testing.T) {
	dir := t.TempDir()

	// Calling generateServiceCert without a CA must fail fast.
	if _, _, _, err := generateServiceCert(dir, "tele-remote", nil, 0, false); err == nil {
		t.Fatalf("expected error when generating leaf cert without CA, got nil")
	}

	// Generate Fleet Root CA.
	caCertPath, caKeyPath, created, err := generateFleetCA(dir, 0, false)
	if err != nil {
		t.Fatalf("generateFleetCA failed: %v", err)
	}
	if !created {
		t.Fatalf("expected initial CA generation to report created=true")
	}

	// Generate two distinct service leaf certs with custom extra hosts.
	teleCertPath, teleKeyPath, created, err := generateServiceCert(
		dir,
		"tele-remote",
		[]string{"10.0.0.5", "tele.example.com"},
		0,
		false,
	)
	if err != nil {
		t.Fatalf("generateServiceCert(tele-remote) failed: %v", err)
	}
	if !created {
		t.Fatalf("expected tele-remote leaf generation to report created=true")
	}

	notifCertPath, notifKeyPath, created, err := generateServiceCert(dir, "notif-server", nil, 0, false)
	if err != nil {
		t.Fatalf("generateServiceCert(notif-server) failed: %v", err)
	}
	if !created {
		t.Fatalf("expected notif-server leaf generation to report created=true")
	}

	// Verify 0600 permissions on all private keys.
	for _, keyPath := range []string{caKeyPath, teleKeyPath, notifKeyPath} {
		info, err := os.Stat(keyPath)
		if err != nil {
			t.Fatalf("stat(%s) failed: %v", keyPath, err)
		}
		if mode := info.Mode().Perm(); mode != 0600 {
			t.Fatalf("expected mode 0600 on %s, got %04o", keyPath, mode)
		}
	}

	// Verify per-service key isolation (distinct RSA moduli).
	caRSA := mustReadRSAPrivateKey(t, caKeyPath)
	teleRSA := mustReadRSAPrivateKey(t, teleKeyPath)
	notifRSA := mustReadRSAPrivateKey(t, notifKeyPath)

	if caRSA.N.Cmp(teleRSA.N) == 0 || caRSA.N.Cmp(notifRSA.N) == 0 || teleRSA.N.Cmp(notifRSA.N) == 0 {
		t.Fatalf("expected distinct RSA moduli across ca, tele-remote, and notif-server keys")
	}

	// Verify both leaf certificates against the CA for ServerAuth and ClientAuth.
	caCert := mustReadCert(t, caCertPath)
	roots := x509.NewCertPool()
	roots.AddCert(caCert)

	teleCert := mustReadCert(t, teleCertPath)
	notifCert := mustReadCert(t, notifCertPath)

	verifyLeaf := func(name string, cert *x509.Certificate, dnsToCheck []string) {
		t.Helper()
		for _, usage := range []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth} {
			for _, dns := range dnsToCheck {
				if _, err := cert.Verify(x509.VerifyOptions{
					Roots:       roots,
					DNSName:     dns,
					CurrentTime: time.Now(),
					KeyUsages:   []x509.ExtKeyUsage{usage},
				}); err != nil {
					t.Fatalf("%s failed x509 verification for dns=%q usage=%v: %v", name, dns, usage, err)
				}
			}
		}
	}

	verifyLeaf("tele-remote", teleCert, []string{
		"localhost",
		"127.0.0.1",
		"tele-remote",
		"tele_remote",
		"10.0.0.5",
		"tele.example.com",
	})
	verifyLeaf("notif-server", notifCert, []string{
		"localhost",
		"127.0.0.1",
		"notif-server",
		"notif_server",
	})

	// Verify idempotency (force=false preserves key bytes and returns created=false).
	origTeleKeyBytes, err := os.ReadFile(teleKeyPath)
	if err != nil {
		t.Fatalf("read tele key failed: %v", err)
	}
	_, _, created, err = generateServiceCert(dir, "tele-remote", []string{"10.0.0.5", "tele.example.com"}, 0, false)
	if err != nil {
		t.Fatalf("idempotent generateServiceCert failed: %v", err)
	}
	if created {
		t.Fatalf("expected created=false on idempotent generateServiceCert call")
	}
	afterTeleKeyBytes, err := os.ReadFile(teleKeyPath)
	if err != nil {
		t.Fatalf("re-read tele key failed: %v", err)
	}
	if string(origTeleKeyBytes) != string(afterTeleKeyBytes) {
		t.Fatalf("expected existing key bytes to be preserved when force=false")
	}

	// Verify force=true rotates the key (created=true and different key bytes).
	_, _, created, err = generateServiceCert(dir, "tele-remote", []string{"10.0.0.5", "tele.example.com"}, 0, true)
	if err != nil {
		t.Fatalf("forced generateServiceCert failed: %v", err)
	}
	if !created {
		t.Fatalf("expected created=true when force=true")
	}
	rotatedTeleKeyBytes, err := os.ReadFile(teleKeyPath)
	if err != nil {
		t.Fatalf("read rotated tele key failed: %v", err)
	}
	if string(origTeleKeyBytes) == string(rotatedTeleKeyBytes) {
		t.Fatalf("expected key rotation when force=true")
	}
}

func TestTLSGen_ValidateServiceName(t *testing.T) {
	dir := t.TempDir()
	if _, _, _, err := generateFleetCA(dir, 0, false); err != nil {
		t.Fatalf("generateFleetCA failed: %v", err)
	}

	invalidNames := []string{"", "../evil", "foo/bar", "foo\\bar", "UpperCase", "ca", "bad.service"}
	for _, name := range invalidNames {
		if _, _, _, err := generateServiceCert(dir, name, nil, 0, false); err == nil {
			t.Fatalf("expected validation error for serviceName=%q, got nil", name)
		}
	}
}

func mustReadCert(t *testing.T, path string) *x509.Certificate {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read cert %s: %v", path, err)
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		t.Fatalf("failed to decode PEM cert %s", path)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("failed to parse x509 cert %s: %v", path, err)
	}
	return cert
}

func mustReadRSAPrivateKey(t *testing.T, path string) *rsa.PrivateKey {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read key %s: %v", path, err)
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		t.Fatalf("failed to decode PEM key %s", path)
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		t.Fatalf("failed to parse RSA key %s: %v", path, err)
	}
	return key
}

func TestKeygen_PermissionsAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	privPath, pubPath, err := generateRSAKeyPair(dir)
	if err != nil {
		t.Fatalf("generateRSAKeyPair failed: %v", err)
	}

	info, err := os.Stat(privPath)
	if err != nil {
		t.Fatalf("stat private.pem failed: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0600 {
		t.Fatalf("expected private.pem mode 0600, got %04o", mode)
	}
	if _, err := os.Stat(pubPath); err != nil {
		t.Fatalf("stat public.pem failed: %v", err)
	}

	pubBytes, err := os.ReadFile(pubPath)
	if err != nil {
		t.Fatalf("read public.pem failed: %v", err)
	}

	t.Setenv("BASTIEN_PRIVATE_KEY_PATH", privPath)
	secret.ResetKeyCache()
	defer secret.ResetKeyCache()

	enc, err := secret.Encrypt("super-secret-value", string(pubBytes))
	if err != nil {
		t.Fatalf("secret.Encrypt failed: %v", err)
	}
	dec, err := secret.Decrypt(enc)
	if err != nil {
		t.Fatalf("secret.Decrypt failed: %v", err)
	}
	if dec != "super-secret-value" {
		t.Fatalf("expected 'super-secret-value', got %q", dec)
	}
}

func TestTLSGen_SPIFFEURIAndExternalCADir(t *testing.T) {
	caDir := t.TempDir()
	bundleTLS := t.TempDir()

	caCertPath, _, _, err := generateFleetCA(caDir, 0, false)
	if err != nil {
		t.Fatalf("generateFleetCA failed: %v", err)
	}

	leafCertPath, leafKeyPath, created, err := generateServiceCertWithOptions(
		bundleTLS,
		caDir,
		"notif-server",
		"obsidian-brain",
		"node-b.mesh",
		[]string{"100.64.0.22"},
		0,
		false,
	)
	if err != nil {
		t.Fatalf("generateServiceCertWithOptions failed: %v", err)
	}
	if !created {
		t.Fatalf("expected created=true for new node leaf certificate")
	}

	// Verify ca.crt was copied into bundleTLS and ca.key was NEVER copied.
	copiedCAPath := bundleTLS + "/ca.crt"
	if !fileExists(copiedCAPath) {
		t.Fatalf("expected ca.crt copied to %s", copiedCAPath)
	}
	if fileExists(bundleTLS + "/ca.key") {
		t.Fatalf("SECURITY VIOLATION: ca.key must NEVER be written to bundle dir %s", bundleTLS)
	}
	if info, statErr := os.Stat(leafKeyPath); statErr != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("expected mode 0600 on %s, got err=%v", leafKeyPath, statErr)
	}

	leafCert := mustReadCert(t, leafCertPath)
	expectedSPIFFE := "spiffe://bastien-antigravity/ns/obsidian-brain/sa/notif-server/node/node-b.mesh"
	foundSPIFFE := false
	for _, u := range leafCert.URIs {
		if u.String() == expectedSPIFFE {
			foundSPIFFE = true
			break
		}
	}
	if !foundSPIFFE {
		t.Fatalf("expected SPIFFE URI SAN %q, got %v", expectedSPIFFE, leafCert.URIs)
	}

	caCert := mustReadCert(t, caCertPath)
	roots := x509.NewCertPool()
	roots.AddCert(caCert)
	for _, host := range []string{"100.64.0.22", "node-b.mesh", "notif-server"} {
		if _, err := leafCert.Verify(x509.VerifyOptions{
			Roots:       roots,
			DNSName:     host,
			CurrentTime: time.Now(),
			KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}); err != nil {
			t.Fatalf("leaf verification failed for host %q: %v", host, err)
		}
	}
}

func TestKeygen_PerServiceIsolation(t *testing.T) {
	privDir := t.TempDir()
	pubDir := t.TempDir()

	p1, pub1, created1, err := generateServiceRSAKeyPair(privDir, pubDir, "notif-server", false)
	if err != nil || !created1 {
		t.Fatalf("generateServiceRSAKeyPair(notif-server) failed: created=%v err=%v", created1, err)
	}
	p2, pub2, created2, err := generateServiceRSAKeyPair(privDir, pubDir, "tele-remote", false)
	if err != nil || !created2 {
		t.Fatalf("generateServiceRSAKeyPair(tele-remote) failed: created=%v err=%v", created2, err)
	}

	// Verify idempotency when force=false
	_, _, createdAgain, err := generateServiceRSAKeyPair(privDir, pubDir, "notif-server", false)
	if err != nil || createdAgain {
		t.Fatalf("expected idempotent created=false on repeat call, got created=%v err=%v", createdAgain, err)
	}

	for _, privPath := range []string{p1, p2} {
		info, statErr := os.Stat(privPath)
		if statErr != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("expected mode 0600 on %s, got err=%v", privPath, statErr)
		}
	}

	k1 := mustReadRSAPrivateKey(t, p1)
	k2 := mustReadRSAPrivateKey(t, p2)
	if k1.N.Cmp(k2.N) == 0 {
		t.Fatal("expected distinct RSA moduli between notif-server and tele-remote")
	}

	pub1Bytes, err := os.ReadFile(pub1)
	if err != nil {
		t.Fatal(err)
	}
	pub2Bytes, err := os.ReadFile(pub2)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("BASTIEN_PRIVATE_KEY", "")
	t.Setenv("BASTIEN_PRIVATE_KEY_PATH", "")
	t.Setenv("BASTIEN_KEYS_DIR", privDir)
	secret.ResetKeyCache()
	defer secret.ResetKeyCache()

	c1, err := secret.Encrypt("notif-secret", string(pub1Bytes))
	if err != nil {
		t.Fatal(err)
	}
	c2, err := secret.Encrypt("tele-secret", string(pub2Bytes))
	if err != nil {
		t.Fatal(err)
	}
	got1, err := secret.DecryptForService(c1, "notif-server")
	if err != nil || got1 != "notif-secret" {
		t.Fatalf("expected notif-server decrypt, got %q (err=%v)", got1, err)
	}
	if _, err := secret.DecryptForService(c2, "notif-server"); err == nil {
		t.Fatal("expected notif-server to reject tele-remote ciphertext")
	}
}

func TestTLSGen_DataPlaneServiceSANs(t *testing.T) {
	dir := t.TempDir()
	caCertPath, _, _, err := generateFleetCA(dir, 0, false)
	if err != nil {
		t.Fatalf("generateFleetCA failed: %v", err)
	}
	caCert := mustReadCert(t, caCertPath)
	roots := x509.NewCertPool()
	roots.AddCert(caCert)

	cases := []struct {
		service string
		hosts   []string
		spiffe  string
	}{
		{
			service: "nats-server",
			hosts:   []string{"nats-server", "nats", "nats-server-docker", "nats-server-prod", "nats-server-local", "localhost", "127.0.0.1", "127.0.0.2"},
			spiffe:  "spiffe://bastien-antigravity/ns/obsidian-brain/sa/nats-server/node/local",
		},
		{
			service: "timescale-db",
			hosts:   []string{"timescale-db", "timescale_db", "rag-db", "rag-db-docker", "rag-db-prod", "rag-db-local", "localhost", "127.0.0.1", "127.0.0.2"},
			spiffe:  "spiffe://bastien-antigravity/ns/obsidian-brain/sa/timescale-db/node/local",
		},
	}

	for _, tc := range cases {
		certPath, _, created, err := generateServiceCert(dir, tc.service, nil, 0, false)
		if err != nil || !created {
			t.Fatalf("generateServiceCert(%s) failed: created=%v err=%v", tc.service, created, err)
		}
		cert := mustReadCert(t, certPath)
		for _, usage := range []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth} {
			for _, host := range tc.hosts {
				if _, verifyErr := cert.Verify(x509.VerifyOptions{
					Roots:       roots,
					DNSName:     host,
					CurrentTime: time.Now(),
					KeyUsages:   []x509.ExtKeyUsage{usage},
				}); verifyErr != nil {
					t.Fatalf("%s failed x509 verify for host=%q usage=%v: %v", tc.service, host, usage, verifyErr)
				}
			}
		}
		foundSPIFFE := false
		for _, u := range cert.URIs {
			if u.String() == tc.spiffe {
				foundSPIFFE = true
				break
			}
		}
		if !foundSPIFFE {
			t.Fatalf("%s missing expected SPIFFE URI SAN %q; got %v", tc.service, tc.spiffe, cert.URIs)
		}
	}
}
