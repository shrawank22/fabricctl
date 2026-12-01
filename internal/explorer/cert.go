package explorer

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
)

func parseCertCN(pemBytes []byte) (string, error) {
	b, _ := pem.Decode(pemBytes)
	if b == nil {
		return "", errors.New("no PEM")
	}
	c, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		return "", err
	}
	return c.Subject.CommonName, nil
}
