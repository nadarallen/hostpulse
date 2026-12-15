package probe

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nadarallen/hostpulse/internal/config"
)

func genCert(t *testing.T, cn string, notBefore, notAfter time.Time, isCA bool, parent *x509.Certificate, parentKey *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey, []byte) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		t.Fatalf("rand.Int: %v", err)
	}

	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		BasicConstraintsValid: true,
		IsCA:                  isCA,
	}
	if isCA {
		tmpl.KeyUsage |= x509.KeyUsageCertSign
	} else {
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		tmpl.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
		tmpl.DNSNames = []string{"localhost"}
	}

	signer := tmpl
	signerKey := key
	if parent != nil {
		signer = parent
		signerKey = parentKey
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, signer, &key.PublicKey, signerKey)
	if err != nil {
		t.Fatalf("CreateCertificate(%s): %v", cn, err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("ParseCertificate(%s): %v", cn, err)
	}
	return cert, key, der
}

func startTLSServer(t *testing.T, cert tls.Certificate) *httptest.Server {
	t.Helper()

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	srv.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func TestTLSExpiryEarliestInChain(t *testing.T) {
	t.Parallel()

	now := time.Now().Truncate(time.Second)
	rootCert, rootKey, _ := genCert(t, "Test Root", now.Add(-time.Hour), now.Add(365*24*time.Hour), true, nil, nil)
	interExpiry := now.Add(10 * 24 * time.Hour)
	interCert, interKey, interDER := genCert(t, "Test Intermediate", now.Add(-time.Hour), interExpiry, true, rootCert, rootKey)
	leafExpiry := now.Add(90 * 24 * time.Hour)
	_, leafKey, leafDER := genCert(t, "Test Leaf", now.Add(-time.Hour), leafExpiry, false, interCert, interKey)

	pool := x509.NewCertPool()
	pool.AddCert(rootCert)

	srv := startTLSServer(t, tls.Certificate{
		Certificate: [][]byte{leafDER, interDER},
		PrivateKey:  leafKey,
	})

	res := runProbe(context.Background(), config.Probe{
		Name:    "chain",
		Type:    "http",
		Target:  srv.URL,
		Timeout: config.Duration(2 * time.Second),
	}, nil, pool)

	if !res.Success {
		t.Fatalf("expected Success=true, got Error=%q", res.Error)
	}
	if !res.TLSVerified {
		t.Error("expected TLSVerified=true")
	}
	if res.TLSNotAfter != interExpiry.Unix() {
		t.Errorf("TLSNotAfter = %d, want intermediate expiry %d (leaf was %d)", res.TLSNotAfter, interExpiry.Unix(), leafExpiry.Unix())
	}
}

func TestTLSExpiryReportedWhenCertExpired(t *testing.T) {
	t.Parallel()

	now := time.Now().Truncate(time.Second)
	rootCert, rootKey, _ := genCert(t, "Test Root", now.Add(-48*time.Hour), now.Add(30*24*time.Hour), true, nil, nil)
	expiredAt := now.Add(-2 * time.Hour)
	_, leafKey, leafDER := genCert(t, "Expired Leaf", now.Add(-24*time.Hour), expiredAt, false, rootCert, rootKey)

	pool := x509.NewCertPool()
	pool.AddCert(rootCert)

	srv := startTLSServer(t, tls.Certificate{
		Certificate: [][]byte{leafDER},
		PrivateKey:  leafKey,
	})

	res := runProbe(context.Background(), config.Probe{
		Name:    "expired",
		Type:    "http",
		Target:  srv.URL,
		Timeout: config.Duration(2 * time.Second),
	}, nil, pool)

	if res.Success {
		t.Fatal("expected Success=false for expired certificate")
	}
	if res.TLSVerified {
		t.Error("expected TLSVerified=false for expired certificate")
	}
	if res.TLSNotAfter == 0 || res.TLSNotAfter != expiredAt.Unix() {
		t.Errorf("TLSNotAfter = %d, want %d (non-zero in the past)", res.TLSNotAfter, expiredAt.Unix())
	}
}

func TestTLSExpiryReportedWhenUntrusted(t *testing.T) {
	t.Parallel()

	now := time.Now().Truncate(time.Second)
	expiry := now.Add(30 * 24 * time.Hour)
	_, key, der := genCert(t, "Self-Signed", now.Add(-time.Hour), expiry, false, nil, nil)

	srv := startTLSServer(t, tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  key,
	})

	res := Run(context.Background(), config.Probe{
		Name:    "untrusted",
		Type:    "http",
		Target:  srv.URL,
		Timeout: config.Duration(2 * time.Second),
	}, nil)

	if res.Success {
		t.Fatal("expected Success=false for untrusted self-signed cert")
	}
	if res.TLSVerified {
		t.Error("expected TLSVerified=false for untrusted cert")
	}
	if res.TLSNotAfter != expiry.Unix() {
		t.Errorf("TLSNotAfter = %d, want %d", res.TLSNotAfter, expiry.Unix())
	}
}

func TestTLSExpiryZeroForPlainHTTP(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	res := Run(context.Background(), config.Probe{
		Name:    "plain",
		Type:    "http",
		Target:  srv.URL,
		Timeout: config.Duration(time.Second),
	}, nil)

	if !res.Success {
		t.Fatalf("expected Success=true, got Error=%q", res.Error)
	}
	if res.TLSNotAfter != 0 {
		t.Errorf("TLSNotAfter = %d, want 0 for plain HTTP", res.TLSNotAfter)
	}
	if res.TLSVerified {
		t.Error("TLSVerified = true, want false for plain HTTP")
	}
}

func TestInsecureSkipVerifyMarksUnverified(t *testing.T) {
	t.Parallel()

	now := time.Now().Truncate(time.Second)
	expiry := now.Add(45 * 24 * time.Hour)
	_, key, der := genCert(t, "Self-Signed", now.Add(-time.Hour), expiry, false, nil, nil)

	srv := startTLSServer(t, tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  key,
	})

	res := Run(context.Background(), config.Probe{
		Name:               "skip-verify",
		Type:               "http",
		Target:             srv.URL,
		Timeout:            config.Duration(2 * time.Second),
		InsecureSkipVerify: true,
	}, nil)

	if !res.Success {
		t.Fatalf("expected Success=true with insecure_skip_verify, got Error=%q", res.Error)
	}
	if res.TLSVerified {
		t.Error("expected TLSVerified=false when insecure_skip_verify=true")
	}
	if res.TLSNotAfter != expiry.Unix() {
		t.Errorf("TLSNotAfter = %d, want %d", res.TLSNotAfter, expiry.Unix())
	}
}
