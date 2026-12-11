package secret

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func TestSealOpen(t *testing.T) {
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	b, err := New(base64.StdEncoding.EncodeToString(k))
	if err != nil || b == nil {
		t.Fatal(err)
	}
	c, _ := b.Seal([]byte("postgres://u:p@h/db"), []byte("client-1"))
	p, err := b.Open(c, []byte("client-1"))
	if err != nil || !bytes.Equal(p, []byte("postgres://u:p@h/db")) {
		t.Fatalf("%v %s", err, p)
	}
	if _, err := b.Open(c, []byte("client-2")); err == nil {
		t.Error("otro cliente no debe poder descifrarlo")
	}
	if box, _ := New(""); box != nil {
		t.Error("sin clave debe quedar deshabilitado")
	}
}
