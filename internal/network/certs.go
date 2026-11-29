package network

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"sort"

	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/runner"
)

// caSubject is how a CA is named on screen: its common name, or the full subject
// when it has none.
func caSubject(c *x509.Certificate) string {
	if c.Subject.CommonName != "" {
		return c.Subject.CommonName
	}
	return c.Subject.String()
}

// ParseCAs reads concatenated PEM certificates. Only certificates with IsCA are
// kept; PEM blocks that are not certificates are ignored. unparsed counts the
// CERTIFICATE blocks that x509.ParseCertificate rejected (garbage, or an encoding
// Go refuses), so the caller can say the list is incomplete. shown is sorted by
// Subject and raw is in the same order.
func ParseCAs(pemBytes []byte) (shown []model.CACert, raw []*x509.Certificate, unparsed int) {
	var certs []*x509.Certificate
	rest := pemBytes
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			unparsed++
			continue
		}
		if !c.IsCA {
			continue
		}
		certs = append(certs, c)
	}
	sort.SliceStable(certs, func(i, j int) bool { return caSubject(certs[i]) < caSubject(certs[j]) })

	shown = make([]model.CACert, 0, len(certs))
	raw = make([]*x509.Certificate, 0, len(certs))
	for _, c := range certs {
		org := ""
		if len(c.Subject.Organization) > 0 {
			org = c.Subject.Organization[0]
		}
		shown = append(shown, model.CACert{
			Subject:      caSubject(c),
			Organization: org,
			NotAfter:     c.NotAfter,
			SelfSigned:   bytes.Equal(c.RawSubject, c.RawIssuer),
		})
		raw = append(raw, c)
	}
	return shown, raw, unparsed
}

// CAs lists the CA certificates in the System keychain
// (`security find-certificate -a -p`). When some certificates could not be parsed
// it still returns those that did, non-nil, together with an error naming the
// count; when the command itself fails it returns nil lists and the error.
func CAs(ctx context.Context, r runner.Runner) ([]model.CACert, []*x509.Certificate, error) {
	out, err := run(ctx, r, casTimeout, SecurityPath, "find-certificate", "-a", "-p", SystemKeychain)
	if err != nil {
		return nil, nil, err
	}
	shown, raw, unparsed := ParseCAs(out)
	if unparsed > 0 {
		return shown, raw, fmt.Errorf("%d certificate(s) in the System keychain could not be parsed", unparsed)
	}
	return shown, raw, nil
}
