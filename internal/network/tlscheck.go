package network

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/phspagiari/onair/internal/model"
)

// TLSHosts are the public hosts the on-demand TLS check connects to.
var TLSHosts = []string{"www.google.com", "github.com", "www.apple.com", "www.wikipedia.org"}

const dialTimeout = 5 * time.Second

// ChainFunc returns the certificate chain a host presents, leaf first.
type ChainFunc func(ctx context.Context, host string) ([]*x509.Certificate, error)

// DialChain opens a TLS connection to host:443 with SNI = host and returns the
// chain the server presents. Verification is off on purpose: the point is to read
// what is presented, including a chain that is not publicly trusted. It sends no
// application data and closes at once. It is the only function in the project that
// opens a network connection.
func DialChain(ctx context.Context, host string) ([]*x509.Certificate, error) {
	return dialChain(ctx, net.JoinHostPort(host, "443"), host)
}

func dialChain(ctx context.Context, addr, serverName string) ([]*x509.Certificate, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	d := tls.Dialer{Config: &tls.Config{ServerName: serverName, InsecureSkipVerify: true}}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	tc, ok := conn.(*tls.Conn)
	if !ok {
		return nil, errors.New("not a TLS connection")
	}
	return tc.ConnectionState().PeerCertificates, nil
}

// CheckTLS fetches the chain of every host in parallel and reports who issued it
// and whether it comes from a CA in localCAs. Results are in the order of hosts.
// LocalCA is set when any certificate in the chain has an issuer equal to the
// subject of a local CA and whose signature verifies against it (see matchesCA), or
// is itself byte-equal to one.
func CheckTLS(ctx context.Context, chain ChainFunc, hosts []string, localCAs []*x509.Certificate) []model.TLSResult {
	results := make([]model.TLSResult, len(hosts))
	var wg sync.WaitGroup
	for i, host := range hosts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = checkOne(ctx, chain, host, localCAs)
		}()
	}
	wg.Wait()
	return results
}

// matchesCA is true when c is byte-equal to ca, or c names ca as its issuer and
// the signature checks out. An InsecureAlgorithmError (an old hash) still counts:
// the certificate really chains to that name and key family, and rejecting it would
// hide SHA-1-signed inspection chains. A same-name CA with a different key does not.
func matchesCA(c, ca *x509.Certificate) bool {
	if bytes.Equal(c.Raw, ca.Raw) {
		return true
	}
	if !bytes.Equal(c.RawIssuer, ca.RawSubject) {
		return false
	}
	err := c.CheckSignatureFrom(ca)
	var insecure x509.InsecureAlgorithmError
	return err == nil || errors.As(err, &insecure)
}

func checkOne(ctx context.Context, chain ChainFunc, host string, localCAs []*x509.Certificate) model.TLSResult {
	res := model.TLSResult{Host: host}
	certs, err := chain(ctx, host)
	if err != nil {
		res.Err, _, _ = strings.Cut(err.Error(), "\n")
		return res
	}
	if len(certs) == 0 {
		res.Err = "no certificates presented"
		return res
	}
	leaf := certs[0]
	if len(leaf.Issuer.Organization) > 0 {
		res.IssuerOrg = leaf.Issuer.Organization[0]
	}
	res.IssuerCN = leaf.Issuer.CommonName
	for _, c := range certs {
		for _, ca := range localCAs {
			if matchesCA(c, ca) {
				res.LocalCA = caSubject(ca)
				return res
			}
		}
	}
	return res
}
