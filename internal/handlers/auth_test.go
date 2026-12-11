package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/vigiadevall/adminback/internal/config"
	"github.com/vigiadevall/adminback/internal/httpx"
)

func TestCodeHashAndRandom(t *testing.T) {
	a := &App{Cfg: &config.Config{JWTSecret: []byte("0123456789abcdef0123456789abcdef")}}
	if a.codeHash("u1", "123456") == a.codeHash("u2", "123456") {
		t.Error("el hash debe depender del usuario")
	}
	for i := 0; i < 50; i++ {
		c, err := randomCode()
		if err != nil || len(c) != 6 {
			t.Fatalf("código %q %v", c, err)
		}
	}
}

func TestUserNormalize(t *testing.T) {
	ok := userInput{FullName: "  Ana   Pérez ", Alias: "ana.p", Email: " Ana@Empresa.COM ", UserType: "power"}
	if msg := ok.normalize(); msg != "" || ok.FullName != "Ana Pérez" || ok.Email != "ana@empresa.com" {
		t.Fatalf("válido: %q %+v", msg, ok)
	}
	bad := "data:image/gif;base64,AAAA"
	for name, in := range map[string]userInput{
		"alias":  {FullName: "A", Alias: "a b", Email: "a@b.co", UserType: "basic"},
		"correo": {FullName: "A", Alias: "abc", Email: "sin-arroba", UserType: "basic"},
		"tipo":   {FullName: "A", Alias: "abc", Email: "a@b.co", UserType: "root"},
		"foto":   {FullName: "A", Alias: "abc", Email: "a@b.co", UserType: "basic", Photo: &bad},
	} {
		if in.normalize() == "" {
			t.Errorf("%s: debía rechazarse", name)
		}
	}
}

func TestRateLimit(t *testing.T) {
	h := httpx.Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }),
		httpx.RateLimit(3, time.Minute))
	codes := []int{}
	for i := 0; i < 5; i++ {
		r := httptest.NewRequest("POST", "/api/auth/request-code", nil)
		r.Header.Set("X-Forwarded-For", "10.0.0.1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		codes = append(codes, w.Code)
	}
	if codes[2] != 204 || codes[3] != 429 || codes[4] != 429 {
		t.Fatalf("códigos: %v", codes)
	}
	r := httptest.NewRequest("POST", "/", nil)
	r.Header.Set("X-Forwarded-For", "10.0.0.2")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 204 {
		t.Errorf("otra IP no debía limitarse: %d", w.Code)
	}
}

func TestClientNormalize(t *testing.T) {
	in := clientInput{Name: " Constructora  Andina ", Identification: " j-123 ", Email: "Info@Andina.com",
		Contacts: []clientContact{{Name: "Ana", Email: "ANA@andina.com", Position: "Gerente"}, {}}}
	if msg := in.normalize(); msg != "" || in.Name != "Constructora Andina" || in.Identification != "J-123" ||
		len(in.Contacts) != 1 || in.Contacts[0].Email != "ana@andina.com" {
		t.Fatalf("%q %+v", msg, in)
	}
	for name, bad := range map[string]clientInput{
		"sin nombre":          {Identification: "1"},
		"sin identificación":  {Name: "X"},
		"correo":              {Name: "X", Identification: "1", Email: "x"},
		"contacto sin nombre": {Name: "X", Identification: "1", Contacts: []clientContact{{Phone: "123"}}},
	} {
		if bad.normalize() == "" {
			t.Errorf("%s: debía rechazarse", name)
		}
	}
}

func TestModuleNormalizeAndToken(t *testing.T) {
	p := 120.5
	in := moduleInput{Code: " HSE ", Name: "Módulo  HSE", Price3m: &p}
	if msg := in.normalize(); msg != "" || in.Code != "hse" || in.Currency != "USD" {
		t.Fatalf("%q %+v", msg, in)
	}
	bad := 1.234
	for name, m := range map[string]moduleInput{
		"código": {Code: "H S E", Name: "x"},
		"moneda": {Code: "hse", Name: "x", Currency: "dolar"},
		"precio": {Code: "hse", Name: "x", Price6m: &bad},
	} {
		if m.normalize() == "" {
			t.Errorf("%s: debía rechazarse", name)
		}
	}
	tok, err := newLicenseToken()
	if err != nil || len(tok) < 40 || tok[:4] != "vga_" {
		t.Fatalf("token %q %v", tok, err)
	}
	if termMonths["12m"] != 12 {
		t.Error("plazo anual")
	}
}
