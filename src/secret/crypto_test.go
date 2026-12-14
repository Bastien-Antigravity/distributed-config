package secret

// =============================================================================
// ESSENTIAL PROCESS:
// Unit test suite verifying RSA keypair generation, token encryption, and
// round-trip ciphertext decryption using temporary test keys and env overrides.
//
// DATA FLOW:
// 1. Input: Randomly generated test RSA keys and plaintext test secrets.
// 2. Logic: Encrypts with Encrypt; decrypts with Decrypt and ProcessConfigSecrets.
// 3. Output: Test assertion results verifying plaintext integrity.
//
// KEY PARAMETERS:
// - t: Testing harness handle.
// =============================================================================

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
)

// -----------------------------------------------------------------------------

func isolateSystemPrivateKey(t *testing.T) {
	t.Helper()
	prev := defaultSystemPrivateKeyPath
	prevKeysDir := defaultKeysDir
	defaultSystemPrivateKeyPath = filepath.Join(t.TempDir(), "nonexistent-system-private.pem")
	defaultKeysDir = filepath.Join(t.TempDir(), "nonexistent-keys-dir")
	t.Setenv("BASTIEN_PRIVATE_KEY", "")
	t.Setenv("BASTIEN_PRIVATE_KEY_PATH", "")
	t.Setenv("BASTIEN_KEYS_DIR", "")
	t.Setenv("BASTIEN_SERVICE_NAME", "")
	SetDefaultServiceName("")
	ResetKeyCache()
	t.Cleanup(func() {
		defaultSystemPrivateKeyPath = prev
		defaultKeysDir = prevKeysDir
		SetDefaultServiceName("")
		ResetKeyCache()
	})
}

func TestEncryptionRoundTrip(t *testing.T) {
	isolateSystemPrivateKey(t)
	// 1. Generate a temporary key pair for the test
	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	pubBytes, err := x509.MarshalPKIXPublicKey(&privKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "PUBLIC KEY",
		Bytes: pubBytes,
	}))

	privPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(privKey),
	})

	// 2. Setup local private.pem for getPrivateKeyForService("") fallback
	tempKeyFile := "./private.pem"
	_ = os.WriteFile(tempKeyFile, privPEM, 0600)
	defer func() {
		_ = os.Remove(tempKeyFile)
	}()

	// 3. Test Encrypt
	original := "bastien-secret-123"
	encrypted, err := Encrypt(original, pubPEM)
	if err != nil {
		t.Fatalf("Encryption failed: %v", err)
	}

	// 4. Test Decrypt
	decrypted, err := Decrypt(encrypted)
	if err != nil {
		t.Fatalf("Decryption failed: %v", err)
	}

	if decrypted != original {
		t.Errorf("Expected %s, got %s", original, decrypted)
	}
}

func TestProcessConfigSecrets(t *testing.T) {
	isolateSystemPrivateKey(t)
	// Setup keys
	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pubBytes, err := x509.MarshalPKIXPublicKey(&privKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubBytes}))
	privPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(privKey)})

	_ = os.WriteFile("./private.pem", privPEM, 0600)
	defer func() {
		_ = os.Remove("./private.pem")
	}()

	// Create encrypted value
	secret := "my-db-password"
	encValue, err := Encrypt(secret, pubPEM)
	if err != nil {
		t.Fatal(err)
	}

	yamlContent := []byte("database:\n  password: " + encValue + "\n  user: admin")

	// Process
	processed, err := ProcessConfigSecrets(yamlContent)
	if err != nil {
		t.Fatal(err)
	}

	if string(processed) == string(yamlContent) {
		t.Error("Content was not decrypted")
	}

	if !testing.Short() {
		expected := "database:\n  password: " + secret + "\n  user: admin"
		if string(processed) != expected {
			t.Errorf("Expected decrypted content, got:\n%s", string(processed))
		}
	}
}

// -----------------------------------------------------------------------------

func TestProcessConfigSecrets_FailFastAndCaching(t *testing.T) {
	isolateSystemPrivateKey(t)
	_ = os.Remove("./private.pem")

	// 1. Plain config without ENC(...) does not require a private key
	plain := []byte("common:\n  name: plain-service\n")
	out, err := ProcessConfigSecrets(plain)
	if err != nil {
		t.Fatalf("Expected plain config without ENC to succeed without key, got: %v", err)
	}
	if string(out) != string(plain) {
		t.Fatalf("Expected unchanged plain content, got: %s", string(out))
	}

	// 2. Config with ENC(...) MUST fail fast when private key is missing
	withEnc := []byte("secret: ENC(dGhpcyBpcyBub3QgYSB2YWxpZCBjaXBoZXJ0ZXh0)")
	if _, err := ProcessConfigSecrets(withEnc); err == nil {
		t.Fatal("Expected ProcessConfigSecrets to fail fast when ENC token is present but private key is missing")
	}

	// 3. Provide private key via BASTIEN_PRIVATE_KEY env var and verify fail-fast on bad ciphertext
	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	privPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(privKey),
	}))
	t.Setenv("BASTIEN_PRIVATE_KEY", privPEM)
	defer ResetKeyCache()

	if _, err := ProcessConfigSecrets(withEnc); err == nil {
		t.Fatal("Expected ProcessConfigSecrets to fail fast on invalid ENC token ciphertext")
	}

	// 4. Valid ENC token decrypts and uses cached key on repeated calls
	pubBytes, err := x509.MarshalPKIXPublicKey(&privKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubBytes}))
	encToken, err := Encrypt("cached-secret-val", pubPEM)
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 3; i++ {
		dec, err := ProcessConfigSecrets([]byte("token: " + encToken))
		if err != nil {
			t.Fatalf("Iteration %d failed: %v", i, err)
		}
		if string(dec) != "token: cached-secret-val" {
			t.Fatalf("Unexpected decrypted output: %s", string(dec))
		}
	}
}

// -----------------------------------------------------------------------------

func TestPrivateKeyLookupPrecedence(t *testing.T) {
	isolateSystemPrivateKey(t)

	// Generate two distinct key pairs: system key and local CWD key
	sysKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	sysPrivPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(sysKey)})
	sysPubBytes, _ := x509.MarshalPKIXPublicKey(&sysKey.PublicKey)
	sysPubPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: sysPubBytes}))

	localKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	localPrivPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(localKey)})
	localPubBytes, _ := x509.MarshalPKIXPublicKey(&localKey.PublicKey)
	localPubPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: localPubBytes}))

	workDir := t.TempDir()
	oldCwd, _ := os.Getwd()
	if err := os.Chdir(workDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldCwd) }()

	if err := os.WriteFile(filepath.Join(workDir, "private.pem"), localPrivPEM, 0600); err != nil {
		t.Fatal(err)
	}

	localCipher, err := Encrypt("local-secret", localPubPEM)
	if err != nil {
		t.Fatal(err)
	}
	sysCipher, err := Encrypt("system-secret", sysPubPEM)
	if err != nil {
		t.Fatal(err)
	}

	// 1. In production, ./private.pem MUST NOT be used when system key is missing
	t.Setenv("APP_ENV", "production")
	ResetKeyCache()
	if _, err := Decrypt(localCipher); err == nil {
		t.Fatal("Expected APP_ENV=production to ignore ./private.pem fallback")
	}

	// 2. Outside production, ./private.pem works when system key does not exist
	t.Setenv("APP_ENV", "")
	ResetKeyCache()
	gotLocal, err := Decrypt(localCipher)
	if err != nil || gotLocal != "local-secret" {
		t.Fatalf("Expected ./private.pem fallback outside production, got %q (err=%v)", gotLocal, err)
	}

	// 3. When system private key exists, it MUST take precedence over ./private.pem
	sysPath := filepath.Join(t.TempDir(), "system-private.pem")
	if err := os.WriteFile(sysPath, sysPrivPEM, 0600); err != nil {
		t.Fatal(err)
	}
	defaultSystemPrivateKeyPath = sysPath
	ResetKeyCache()
	gotSys, err := Decrypt(sysCipher)
	if err != nil || gotSys != "system-secret" {
		t.Fatalf("Expected system key precedence over ./private.pem, got %q (err=%v)", gotSys, err)
	}
	if _, err := Decrypt(localCipher); err == nil {
		t.Fatal("Expected localCipher not to decrypt when system key takes precedence")
	}
}

// -----------------------------------------------------------------------------

func TestVolatileEncryptDecrypt_PKIXAndPKCS1(t *testing.T) {
	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	pkixPubBytes, err := x509.MarshalPKIXPublicKey(&privKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pkixPubPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pkixPubBytes}))
	pkcs1PubPEM := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PUBLIC KEY", Bytes: x509.MarshalPKCS1PublicKey(&privKey.PublicKey)}))

	pkcs1PrivPEM := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(privKey)}))
	pkcs8PrivBytes, err := x509.MarshalPKCS8PrivateKey(privKey)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8PrivPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8PrivBytes}))

	encPKIX, err := EncryptVolatile("volatile-secret-pkix", pkixPubPEM)
	if err != nil {
		t.Fatalf("EncryptVolatile PKIX failed: %v", err)
	}
	decPKCS1, err := DecryptWithPrivateKeyPEM(encPKIX, pkcs1PrivPEM)
	if err != nil || decPKCS1 != "volatile-secret-pkix" {
		t.Fatalf("DecryptWithPrivateKeyPEM PKCS1 failed: got %q err=%v", decPKCS1, err)
	}

	encPKCS1, err := EncryptVolatile("volatile-secret-pkcs1", pkcs1PubPEM)
	if err != nil {
		t.Fatalf("EncryptVolatile PKCS1 failed: %v", err)
	}
	decPKCS8, err := DecryptWithPrivateKeyPEM(encPKCS1, pkcs8PrivPEM)
	if err != nil || decPKCS8 != "volatile-secret-pkcs1" {
		t.Fatalf("DecryptWithPrivateKeyPEM PKCS8 failed: got %q err=%v", decPKCS8, err)
	}
}

// -----------------------------------------------------------------------------

func TestGenerateEphemeralKeyPairPEM_RoundTrip(t *testing.T) {
	pubPEM, privPEM, err := GenerateEphemeralKeyPairPEM(0)
	if err != nil {
		t.Fatalf("GenerateEphemeralKeyPairPEM(0) failed: %v", err)
	}
	enc, err := EncryptVolatile("ephemeral-roundtrip-token", pubPEM)
	if err != nil {
		t.Fatalf("EncryptVolatile failed: %v", err)
	}
	dec, err := DecryptWithPrivateKeyPEM(enc, privPEM)
	if err != nil || dec != "ephemeral-roundtrip-token" {
		t.Fatalf("round-trip failed: got %q err=%v", dec, err)
	}
	if _, _, err := GenerateEphemeralKeyPairPEM(1024); err == nil {
		t.Fatal("expected error for unsupported 1024-bit RSA size")
	}
}

// -----------------------------------------------------------------------------

func TestDecryptWithPrivateKeyPEM_DoesNotMutateKeyCache(t *testing.T) {
	isolateSystemPrivateKey(t)
	pubPEM, privPEM, err := GenerateEphemeralKeyPairPEM(2048)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := EncryptVolatile("no-cache-pollution", pubPEM)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := DecryptWithPrivateKeyPEM(enc, privPEM)
	if err != nil || dec != "no-cache-pollution" {
		t.Fatalf("volatile decrypt failed: got %q err=%v", dec, err)
	}
	keyCacheMu.RLock()
	cached := cachedKey
	keyCacheMu.RUnlock()
	if cached != nil {
		t.Fatal("DecryptWithPrivateKeyPEM must not populate or mutate global cachedKey")
	}
}

// -----------------------------------------------------------------------------

func TestScopedServicePrivateKeyIsolation(t *testing.T) {
	isolateSystemPrivateKey(t)

	keysDir := t.TempDir()
	t.Setenv("BASTIEN_KEYS_DIR", keysDir)

	notifPub, notifPriv, err := GenerateEphemeralKeyPairPEM(2048)
	if err != nil {
		t.Fatal(err)
	}
	telePub, telePriv, err := GenerateEphemeralKeyPairPEM(2048)
	if err != nil {
		t.Fatal(err)
	}
	legacyPub, legacyPriv, err := GenerateEphemeralKeyPairPEM(2048)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(keysDir, "notif-server.pem"), []byte(notifPriv), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(keysDir, "tele-remote.pem"), []byte(telePriv), 0600); err != nil {
		t.Fatal(err)
	}
	legacyPath := filepath.Join(t.TempDir(), "legacy-private.pem")
	if err := os.WriteFile(legacyPath, []byte(legacyPriv), 0600); err != nil {
		t.Fatal(err)
	}
	defaultSystemPrivateKeyPath = legacyPath

	notifCipher, err := Encrypt("notif-bot-secret", notifPub)
	if err != nil {
		t.Fatal(err)
	}
	teleCipher, err := Encrypt("tele-bot-secret", telePub)
	if err != nil {
		t.Fatal(err)
	}
	legacyCipher, err := Encrypt("legacy-shared-secret", legacyPub)
	if err != nil {
		t.Fatal(err)
	}

	// 1. notif-server decrypts its own scoped ciphertext.
	gotNotif, err := DecryptForService(notifCipher, "notif-server")
	if err != nil || gotNotif != "notif-bot-secret" {
		t.Fatalf("expected notif-server scoped decrypt success, got %q (err=%v)", gotNotif, err)
	}

	// 2. Underscore capability slug also resolves hyphenated notif-server.pem.
	gotNotifUnder, err := DecryptForService(notifCipher, "notif_server")
	if err != nil || gotNotifUnder != "notif-bot-secret" {
		t.Fatalf("expected notif_server alias decrypt success, got %q (err=%v)", gotNotifUnder, err)
	}

	// 3. Cross-service isolation: notif-server MUST NOT decrypt tele-remote ciphertext or legacy ciphertext.
	if _, err := DecryptForService(teleCipher, "notif-server"); err == nil {
		t.Fatal("expected notif-server to fail decrypting tele-remote ciphertext")
	}
	if _, err := DecryptForService(legacyCipher, "notif-server"); err == nil {
		t.Fatal("expected notif-server with scoped key to fail fast on legacy ciphertext (zero silent fallback)")
	}

	// 4. tele-remote decrypts its own scoped ciphertext.
	gotTele, err := DecryptForService(teleCipher, "tele-remote")
	if err != nil || gotTele != "tele-bot-secret" {
		t.Fatalf("expected tele-remote scoped decrypt success, got %q (err=%v)", gotTele, err)
	}

	// 5. Service without a dedicated <service>.pem still falls back cleanly to legacy private.pem.
	gotLegacy, err := DecryptForService(legacyCipher, "unscoped-service")
	if err != nil || gotLegacy != "legacy-shared-secret" {
		t.Fatalf("expected legacy fallback for unscoped-service, got %q (err=%v)", gotLegacy, err)
	}
}

// -----------------------------------------------------------------------------

func TestScopedPrivateKey_PathConfinementAndAliases(t *testing.T) {
	ResetKeyCache()
	defer ResetKeyCache()

	outerDir := t.TempDir()
	keysDir := filepath.Join(outerDir, "keys")
	if err := os.MkdirAll(keysDir, 0o700); err != nil {
		t.Fatalf("mkdir keysDir: %v", err)
	}

	outerPub, outerPriv, err := GenerateEphemeralKeyPairPEM(2048)
	if err != nil {
		t.Fatalf("GenerateEphemeralKeyPairPEM(outer) failed: %v", err)
	}
	wdPub, wdPriv, err := GenerateEphemeralKeyPairPEM(2048)
	if err != nil {
		t.Fatalf("GenerateEphemeralKeyPairPEM(watchdog) failed: %v", err)
	}

	// Place a sensitive private key outside keysDir and a valid watchdog-agent key inside keysDir.
	outsideKeyPath := filepath.Join(outerDir, "private.pem")
	if err := os.WriteFile(outsideKeyPath, []byte(outerPriv), 0o600); err != nil {
		t.Fatalf("write outside private.pem: %v", err)
	}
	if err := os.WriteFile(filepath.Join(keysDir, "watchdog-agent.pem"), []byte(wdPriv), 0o600); err != nil {
		t.Fatalf("write watchdog-agent.pem: %v", err)
	}

	// Symlink inside keysDir pointing outside keysDir.
	if err := os.Symlink(outsideKeyPath, filepath.Join(keysDir, "escaped-link.pem")); err != nil {
		t.Fatalf("create escape symlink: %v", err)
	}
	// Directory masquerading as a key file.
	if err := os.Mkdir(filepath.Join(keysDir, "dir-service.pem"), 0o700); err != nil {
		t.Fatalf("mkdir dir-service.pem: %v", err)
	}
	// Oversized file (> 1 MiB).
	oversized := make([]byte, (1<<20)+128)
	if err := os.WriteFile(filepath.Join(keysDir, "huge-service.pem"), oversized, 0o600); err != nil {
		t.Fatalf("write huge-service.pem: %v", err)
	}

	outerCipher, err := EncryptVolatile("outer-secret", outerPub)
	if err != nil {
		t.Fatalf("EncryptVolatile(outer): %v", err)
	}
	wdCipher, err := EncryptVolatile("watchdog-secret", wdPub)
	if err != nil {
		t.Fatalf("EncryptVolatile(watchdog): %v", err)
	}

	prevDefault := defaultSystemPrivateKeyPath
	defaultSystemPrivateKeyPath = outsideKeyPath
	defer func() { defaultSystemPrivateKeyPath = prevDefault }()

	t.Setenv("BASTIEN_PRIVATE_KEY", "")
	t.Setenv("BASTIEN_PRIVATE_KEY_PATH", "")
	t.Setenv("BASTIEN_KEYS_DIR", keysDir)

	// 1. Traversal / absolute / slash identities MUST fail fast and NEVER fall back to outsideKeyPath.
	for _, badIdentity := range []string{"../private", "/etc/passwd", "svc/../../private", `svc\..\private`, "bad..name"} {
		if _, err := DecryptForService(outerCipher, badIdentity); err == nil {
			t.Fatalf("expected invalid service identity %q to fail fast without legacy fallback", badIdentity)
		}
	}

	// 2. Symlink pointing outside keysDir MUST be rejected by os.OpenRoot.
	if _, err := DecryptForService(outerCipher, "escaped-link"); err == nil {
		t.Fatal("expected symlink escaping keysDir to be rejected")
	}

	// 3. Directory named <service>.pem MUST be rejected.
	if _, err := DecryptForService(outerCipher, "dir-service"); err == nil {
		t.Fatal("expected directory key path to be rejected")
	}

	// 4. Oversized (>1 MiB) key file MUST be rejected.
	if _, err := DecryptForService(outerCipher, "huge-service"); err == nil {
		t.Fatal("expected oversized key file to be rejected")
	}

	// 5. Explicit trusted alias: log-shipper resolves watchdog-agent.pem safely.
	got, err := DecryptForService(wdCipher, "log-shipper")
	if err != nil || got != "watchdog-secret" {
		t.Fatalf("expected trusted alias log-shipper -> watchdog-agent.pem to decrypt, got %q (err=%v)", got, err)
	}
}
