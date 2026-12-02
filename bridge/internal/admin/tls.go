package admin

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"

	"lanbridge/internal/config"
)

const (
	certFile     = "tls.pem"
	certLifetime = 825 * 24 * time.Hour // the longest browsers accept
	certRenew    = 30 * 24 * time.Hour
)

// LoadCertificate returns the page's own certificate and its SHA-256 fingerprint, making a new self-signed one
// when there is none or it is about to expire.
func LoadCertificate(dir string, now time.Time) (tls.Certificate, string, error) {
	if data, err := os.ReadFile(filepath.Join(dir, certFile)); err == nil {
		if cert, err := tls.X509KeyPair(data, data); err == nil && cert.Leaf != nil && now.Before(cert.Leaf.NotAfter.Add(-certRenew)) {
			return cert, fingerprint(cert), nil
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("admin certificate: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("admin certificate: %w", err)
	}
	tmpl := x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "BB-Printer bridge"}, DNSNames: []string{"bridge.local"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(certLifetime),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("admin certificate: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("admin certificate: %w", err)
	}
	data := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})...)
	if err := config.WriteSecretFile(dir, certFile, data); err != nil {
		return tls.Certificate{}, "", err
	}
	cert, err := tls.X509KeyPair(data, data)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("admin certificate: %w", err)
	}
	return cert, fingerprint(cert), nil
}

func fingerprint(c tls.Certificate) string {
	sum := sha256.Sum256(c.Certificate[0])
	return hex.EncodeToString(sum[:])
}
