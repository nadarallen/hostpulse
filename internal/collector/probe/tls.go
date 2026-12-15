package probe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/url"
	"time"
)

func earliestExpiry(chains [][]*x509.Certificate, peers []*x509.Certificate) time.Time {
	var earliest time.Time

	for _, chain := range chains {
		for _, cert := range chain {
			if cert == nil {
				continue
			}
			if earliest.IsZero() || cert.NotAfter.Before(earliest) {
				earliest = cert.NotAfter
			}
		}
	}
	if !earliest.IsZero() {
		return earliest
	}

	for _, cert := range peers {
		if cert == nil {
			continue
		}
		if earliest.IsZero() || cert.NotAfter.Before(earliest) {
			earliest = cert.NotAfter
		}
	}
	return earliest
}

// fetchCertsInsecure dials addr with InsecureSkipVerify only to read the certificates.
func fetchCertsInsecure(ctx context.Context, addr, serverName string) ([]*x509.Certificate, error) {
	cfg := &tls.Config{
		InsecureSkipVerify: true, // #nosec G402 -- fallback certificate inspection only; never changes probe Success.
		MinVersion:         tls.VersionTLS12,
	}
	if serverName != "" && net.ParseIP(serverName) == nil {
		cfg.ServerName = serverName
	}

	dialer := tls.Dialer{Config: cfg}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = conn.Close()
	}()

	tlsConn, ok := conn.(*tls.Conn)
	if !ok {
		return nil, errors.New("unexpected non-TLS connection")
	}
	return tlsConn.ConnectionState().PeerCertificates, nil
}

func isTLSVerificationError(err error) bool {
	var tlsVerify *tls.CertificateVerificationError
	var certInvalid x509.CertificateInvalidError
	var unknownAuth x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var sysErr x509.SystemRootsError
	var unhandledCrit x509.UnhandledCriticalExtension
	return errors.As(err, &tlsVerify) ||
		errors.As(err, &certInvalid) ||
		errors.As(err, &unknownAuth) ||
		errors.As(err, &hostErr) ||
		errors.As(err, &sysErr) ||
		errors.As(err, &unhandledCrit)
}

func tlsDialAddr(rawURL string) (addr, serverName string, ok bool) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return "", "", false
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return net.JoinHostPort(host, port), host, true
}
