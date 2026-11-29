package network

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/runner"
)

type testCert struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

var testSerial int64

// issue builds a certificate at test time. parent nil means self-signed.
func issue(t *testing.T, subject pkix.Name, isCA bool, parent *testCert) *testCert {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	testSerial++
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(testSerial),
		Subject:               subject,
		NotBefore:             time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:              time.Date(2036, 1, 1, 0, 0, 0, 0, time.UTC),
		BasicConstraintsValid: true,
		IsCA:                  isCA,
		KeyUsage:              x509.KeyUsageDigitalSignature,
	}
	if isCA {
		tmpl.KeyUsage |= x509.KeyUsageCertSign
	}
	signer, signerKey := tmpl, key
	if parent != nil {
		signer, signerKey = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, signer, &key.PublicKey, signerKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &testCert{cert: cert, key: key}
}

func name(cn, org string) pkix.Name {
	n := pkix.Name{CommonName: cn}
	if org != "" {
		n.Organization = []string{org}
	}
	return n
}

// pki is a local (System-keychain style) hierarchy and an unrelated public-style one.
type pki struct {
	root, inter, leaf          *testCert // local: root -> intermediate -> leaf
	pubRoot, pubInter, pubLeaf *testCert // unrelated public-style chain
}

func newPKI(t *testing.T) pki {
	t.Helper()
	var p pki
	p.root = issue(t, name("Example Local Root CA", "Example Corp"), true, nil)
	p.inter = issue(t, name("Example Local Issuing CA", "Example Corp"), true, p.root)
	p.leaf = issue(t, name("www.example.com", "Example Web"), false, p.inter)
	p.pubRoot = issue(t, name("Public Root X1", "Public Trust Example"), true, nil)
	p.pubInter = issue(t, name("Public Issuing R3", "Public Trust Example"), true, p.pubRoot)
	p.pubLeaf = issue(t, name("www.public.example", ""), false, p.pubInter)
	return p
}

func pemOf(c *x509.Certificate) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
}

func TestParseCAs(t *testing.T) {
	p := newPKI(t)
	var in []byte
	in = append(in, pemOf(p.inter.cert)...) // intentionally out of subject order
	in = append(in, pemOf(p.leaf.cert)...)  // not a CA: skipped
	in = append(in, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("not der")})...)
	in = append(in, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("whatever")})...)
	in = append(in, pemOf(p.root.cert)...)
	noCN := issue(t, pkix.Name{Organization: []string{"Org Only"}, Country: []string{"BR"}}, true, nil)
	in = append(in, pemOf(noCN.cert)...)

	shown, raw, unparsed := ParseCAs(in)
	if unparsed != 1 {
		t.Errorf("unparsed = %d, want 1 (the garbage CERTIFICATE block; the PRIVATE KEY block is not counted)", unparsed)
	}
	if len(shown) != 3 || len(raw) != 3 {
		t.Fatalf("got %d shown, %d raw: %+v", len(shown), len(raw), shown)
	}
	wantSubjects := []string{"Example Local Issuing CA", "Example Local Root CA", noCN.cert.Subject.String()}
	// sorted by Subject as displayed
	for i, w := range wantSubjects {
		if shown[i].Subject != w {
			t.Errorf("shown[%d].Subject = %q, want %q", i, shown[i].Subject, w)
		}
	}
	for i := range shown {
		if shown[i].Subject != caSubject(raw[i]) {
			t.Errorf("raw[%d] not aligned with shown[%d]", i, i)
		}
	}
	byName := map[string]model.CACert{}
	for _, c := range shown {
		byName[c.Subject] = c
	}
	root, inter := byName["Example Local Root CA"], byName["Example Local Issuing CA"]
	if !root.SelfSigned || inter.SelfSigned {
		t.Errorf("self-signed: root=%v inter=%v", root.SelfSigned, inter.SelfSigned)
	}
	if root.Organization != "Example Corp" || !root.NotAfter.Equal(p.root.cert.NotAfter) {
		t.Errorf("root = %+v", root)
	}
}

func TestParseCAsEmpty(t *testing.T) {
	shown, raw, unparsed := ParseCAs(nil)
	if shown == nil || raw == nil || len(shown) != 0 || len(raw) != 0 || unparsed != 0 {
		t.Errorf("want empty non-nil, got %#v %#v", shown, raw)
	}
}

func TestCAs(t *testing.T) {
	p := newPKI(t)
	in := append(pemOf(p.root.cert), pemOf(p.leaf.cert)...)
	fake := &runner.Fake{Responses: map[string]runner.FakeResponse{kCAs: {Stdout: in}}}
	shown, raw, err := CAs(context.Background(), fake)
	if err != nil || len(shown) != 1 || len(raw) != 1 || shown[0].Subject != "Example Local Root CA" {
		t.Fatalf("got %+v %d %v", shown, len(raw), err)
	}

	fake = &runner.Fake{Responses: map[string]runner.FakeResponse{kCAs: {Err: errors.New("boom")}}}
	if _, _, err := CAs(context.Background(), fake); err == nil {
		t.Error("runner error must be returned")
	}
	fake = &runner.Fake{Responses: map[string]runner.FakeResponse{kCAs: {ExitCode: 44}}}
	if _, _, err := CAs(context.Background(), fake); err == nil {
		t.Error("non-zero exit must be an error")
	}
	fake = &runner.Fake{Responses: map[string]runner.FakeResponse{kCAs: {}}}
	shown, raw, err = CAs(context.Background(), fake)
	if err != nil || shown == nil || raw == nil || len(shown) != 0 {
		t.Errorf("empty keychain: %#v %#v %v", shown, raw, err)
	}
}

func TestCAsKeepsParsedCertificatesWhenSomeFailToParse(t *testing.T) {
	p := newPKI(t)
	garbage := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("not der")})
	in := append(garbage, pemOf(p.root.cert)...)
	in = append(in, garbage...)
	fake := &runner.Fake{Responses: map[string]runner.FakeResponse{kCAs: {Stdout: in}}}
	shown, raw, err := CAs(context.Background(), fake)
	if len(shown) != 1 || len(raw) != 1 || shown[0].Subject != "Example Local Root CA" {
		t.Errorf("parsed certificate lost: %+v", shown)
	}
	if err == nil || err.Error() != "2 certificate(s) in the System keychain could not be parsed" {
		t.Errorf("err = %v", err)
	}
}
