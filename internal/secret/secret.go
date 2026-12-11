// Package secret cifra datos sensibles en reposo (AES-256-GCM), p.ej. las credenciales
// de la base de datos de cada cliente. La clave sale de CREDENTIALS_KEY (32 bytes en base64).
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
)

// ErrNoKey: no hay clave configurada (CREDENTIALS_KEY).
var ErrNoKey = errors.New("CREDENTIALS_KEY no está configurada")

type Box struct{ aead cipher.AEAD }

// New crea el cifrador a partir de la clave en base64 (32 bytes). Vacía = deshabilitado (nil, nil).
func New(keyB64 string) (*Box, error) {
	if keyB64 == "" {
		return nil, nil
	}
	key, err := base64.StdEncoding.DecodeString(keyB64)
	if err != nil {
		key, err = base64.RawURLEncoding.DecodeString(keyB64)
	}
	if err != nil || len(key) != 32 {
		return nil, errors.New("CREDENTIALS_KEY debe ser de 32 bytes en base64")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Seal cifra plain; ad (p.ej. el id del cliente) amarra el dato a su registro.
func (b *Box) Seal(plain, ad []byte) ([]byte, error) {
	if b == nil {
		return nil, ErrNoKey
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return b.aead.Seal(nonce, nonce, plain, ad), nil
}

// Open descifra lo que produjo Seal con el mismo ad.
func (b *Box) Open(data, ad []byte) ([]byte, error) {
	if b == nil {
		return nil, ErrNoKey
	}
	n := b.aead.NonceSize()
	if len(data) < n {
		return nil, errors.New("dato cifrado inválido")
	}
	return b.aead.Open(nil, data[:n], data[n:], ad)
}
