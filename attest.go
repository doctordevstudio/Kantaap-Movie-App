package main

import (
	"bytes"
	"crypto/x509"
	"encoding/asn1"
	"encoding/hex"
	"errors"
	"strings"
)

// AttestInfo is what we learn from an Android Keystore key attestation chain.
type AttestInfo struct {
	Level  int // 0 software, 1 TEE, 2 StrongBox
	Pkg    string
	Digest []string
}

var oidKeyAttestation = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 11129, 2, 1, 17}

func asn1Children(b []byte) ([]asn1.RawValue, error) {
	var out []asn1.RawValue
	for len(b) > 0 {
		var v asn1.RawValue
		rest, err := asn1.Unmarshal(b, &v)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		b = rest
	}
	return out, nil
}

// verifyAttestation checks: chain signatures, pinned root, leaf key == device key, challenge,
// key security level, package name and signing-certificate digest of the attested app.
func (a *App) verifyAttestation(chain [][]byte, challenge, devPub []byte) (*AttestInfo, error) {
	if len(chain) < 2 || len(chain) > 8 {
		return nil, errors.New("attestation chain missing")
	}
	certs := make([]*x509.Certificate, len(chain))
	for i, der := range chain {
		c, err := x509.ParseCertificate(der)
		if err != nil {
			return nil, errors.New("attestation certificate unreadable")
		}
		certs[i] = c
	}
	for i := 0; i < len(certs)-1; i++ {
		if err := certs[i+1].CheckSignature(certs[i].SignatureAlgorithm, certs[i].RawTBSCertificate, certs[i].Signature); err != nil {
			return nil, errors.New("attestation chain signature invalid")
		}
	}
	root := certs[len(certs)-1]
	if err := root.CheckSignature(root.SignatureAlgorithm, root.RawTBSCertificate, root.Signature); err != nil {
		return nil, errors.New("attestation root is not self-signed")
	}
	pins := a.sList("security", "attestPins")
	if len(pins) == 0 {
		return nil, errors.New("no attestation root pin configured (Settings > App security)")
	}
	rootPin, ok := hex.EncodeToString(sha256Bytes(root.RawSubjectPublicKeyInfo)), false
	for _, p := range pins {
		if strings.EqualFold(strings.ReplaceAll(strings.TrimSpace(p), ":", ""), rootPin) {
			ok = true
		}
	}
	if !ok {
		return nil, errors.New("attestation root is not trusted")
	}
	leaf := certs[0]
	if !bytes.Equal(leaf.RawSubjectPublicKeyInfo, devPub) {
		return nil, errors.New("attested key differs from device key")
	}
	var ext []byte
	for _, e := range leaf.Extensions {
		if e.Id.Equal(oidKeyAttestation) {
			ext = e.Value
		}
	}
	if ext == nil {
		return nil, errors.New("key attestation extension missing")
	}
	top, err := asn1Children(ext)
	if err != nil || len(top) == 0 {
		return nil, errors.New("attestation extension unreadable")
	}
	f, err := asn1Children(top[0].Bytes)
	if err != nil || len(f) < 8 || len(f[1].Bytes) == 0 || len(f[3].Bytes) == 0 {
		return nil, errors.New("attestation record malformed")
	}
	info := &AttestInfo{Level: int(f[1].Bytes[0])}
	if km := int(f[3].Bytes[0]); km < info.Level {
		info.Level = km
	}
	if !bytes.Equal(f[4].Bytes, challenge) {
		return nil, errors.New("attestation challenge mismatch")
	}
	for _, list := range []asn1.RawValue{f[6], f[7]} {
		items, err := asn1Children(list.Bytes)
		if err != nil {
			continue
		}
		for _, it := range items {
			if it.Class != asn1.ClassContextSpecific || it.Tag != 709 {
				continue
			}
			inner, err := asn1Children(it.Bytes)
			if err != nil || len(inner) == 0 {
				continue
			}
			seq, err := asn1Children(inner[0].Bytes)
			if err != nil || len(seq) == 0 {
				continue
			}
			parts, err := asn1Children(seq[0].Bytes)
			if err != nil || len(parts) < 2 {
				continue
			}
			if pk, err := asn1Children(parts[0].Bytes); err == nil && len(pk) > 0 {
				if pf, err := asn1Children(pk[0].Bytes); err == nil && len(pf) > 0 {
					info.Pkg = string(pf[0].Bytes)
				}
			}
			if dg, err := asn1Children(parts[1].Bytes); err == nil {
				for _, d := range dg {
					info.Digest = append(info.Digest, hex.EncodeToString(d.Bytes))
				}
			}
		}
	}
	if min := a.sInt("security", "minSecLevel"); info.Level < min {
		return nil, errors.New("device key is not stored in secure hardware")
	}
	if pk := a.sList("security", "allowedPkgs"); len(pk) > 0 && !containsStr(pk, info.Pkg) {
		return nil, errors.New("package name not allowed")
	}
	if certs := a.sList("security", "allowedCerts"); len(certs) > 0 {
		match := false
		for _, d := range info.Digest {
			for _, c := range certs {
				if strings.EqualFold(strings.ReplaceAll(strings.TrimSpace(c), ":", ""), d) {
					match = true
				}
			}
		}
		if !match {
			return nil, errors.New("app signing certificate not allowed")
		}
	}
	return info, nil
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
