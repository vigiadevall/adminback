// Package mail envía correos transaccionales (SMTP) a partir de plantillas HTML
// con la marca de la empresa (logo y color corporativo).
package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// Config de SMTP. From y Password vacíos = envío deshabilitado.
type Config struct {
	Host     string // p.ej. smtp.gmail.com
	Port     int    // 587 (STARTTLS) o 465 (TLS directo)
	From     string // cuenta que envía (SEND_EMAIL)
	Password string // clave de aplicación (PASSEMAIL)
	FromName string // nombre visible del remitente
}

// Inline es una imagen incrustada en el HTML con <img src="cid:CID">.
type Inline struct {
	CID         string
	ContentType string
	Data        []byte
}

type Message struct {
	To      string
	Subject string
	HTML    string
	Text    string
	Inline  []Inline
}

// Sender envía mensajes. Es una interfaz para poder sustituirla en pruebas.
type Sender interface {
	Enabled() bool
	Send(ctx context.Context, m Message) error
	// SendBatch envía varios mensajes uno a uno reutilizando la misma conexión SMTP
	// (se reconecta solo si la conexión se pierde o cada batchPerConn mensajes).
	// Devuelve un error por mensaje (nil = enviado), en el mismo orden.
	SendBatch(ctx context.Context, list []Message) []error
}

func New(cfg Config) Sender {
	if cfg.From == "" || cfg.Password == "" || cfg.Host == "" {
		slog.Warn("envío de correos deshabilitado: define SEND_EMAIL y PASSEMAIL")
		return disabled{}
	}
	if cfg.Port == 0 {
		cfg.Port = 587
	}
	// Las claves de aplicación de Google se muestran con espacios; no forman parte de la clave.
	cfg.Password = strings.ReplaceAll(cfg.Password, " ", "")
	return &smtpSender{cfg: cfg}
}

// ErrDisabled indica que no hay configuración de correo.
var ErrDisabled = errors.New("envío de correos deshabilitado")

type disabled struct{}

func (disabled) Enabled() bool                       { return false }
func (disabled) Send(context.Context, Message) error { return ErrDisabled }
func (disabled) SendBatch(_ context.Context, list []Message) []error {
	out := make([]error, len(list))
	for i := range out {
		out[i] = ErrDisabled
	}
	return out
}

type smtpSender struct{ cfg Config }

func (s *smtpSender) Enabled() bool { return true }

// Mensajes por conexión (Gmail y otros cortan sesiones muy largas).
const batchPerConn = 80

// Tiempo máximo por mensaje dentro de una conexión compartida.
const perMessageTimeout = 30 * time.Second

func (s *smtpSender) Send(ctx context.Context, m Message) error {
	return s.SendBatch(ctx, []Message{m})[0]
}

// connect abre la conexión, cifra (TLS directo o STARTTLS) y se autentica.
func (s *smtpSender) connect(ctx context.Context) (*smtp.Client, net.Conn, error) {
	addr := net.JoinHostPort(s.cfg.Host, strconv.Itoa(s.cfg.Port))
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	tlsCfg := &tls.Config{ServerName: s.cfg.Host, MinVersion: tls.VersionTLS12}
	var conn net.Conn
	var err error
	if s.cfg.Port == 465 {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, tlsCfg)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("conexión SMTP: %w", err)
	}
	_ = conn.SetDeadline(time.Now().Add(perMessageTimeout))
	c, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		conn.Close()
		return nil, nil, fmt.Errorf("cliente SMTP: %w", err)
	}
	if s.cfg.Port != 465 {
		// Nunca se envían credenciales sin cifrar.
		if ok, _ := c.Extension("STARTTLS"); !ok {
			c.Close()
			return nil, nil, errors.New("el servidor SMTP no ofrece STARTTLS")
		}
		if err := c.StartTLS(tlsCfg); err != nil {
			c.Close()
			return nil, nil, fmt.Errorf("STARTTLS: %w", err)
		}
	}
	if err := c.Auth(smtp.PlainAuth("", s.cfg.From, s.cfg.Password, s.cfg.Host)); err != nil {
		c.Close()
		return nil, nil, fmt.Errorf("autenticación SMTP: %w", err)
	}
	return c, conn, nil
}

// deliver envía un mensaje por una conexión abierta. Si el servidor rechaza el
// destinatario, la sesión sigue usable (RSET); si falla la conexión, hay que reconectar.
func deliver(c *smtp.Client, from, to string, raw []byte) (err error, broken bool) {
	if err := c.Mail(from); err != nil {
		return err, true
	}
	if err := c.Rcpt(to); err != nil {
		_ = c.Reset()
		return fmt.Errorf("destinatario: %w", err), false
	}
	wc, err := c.Data()
	if err != nil {
		return err, true
	}
	if _, err := wc.Write(raw); err != nil {
		wc.Close()
		return err, true
	}
	if err := wc.Close(); err != nil {
		return err, true
	}
	return nil, false
}

func (s *smtpSender) SendBatch(ctx context.Context, list []Message) []error {
	errs := make([]error, len(list))
	var c *smtp.Client
	var conn net.Conn
	sent := 0
	closeConn := func(quit bool) {
		if c == nil {
			return
		}
		if quit {
			_ = c.Quit()
		}
		_ = c.Close()
		c, conn = nil, nil
	}
	defer closeConn(true)
	for i, m := range list {
		if err := ctx.Err(); err != nil {
			errs[i] = err
			continue
		}
		raw, err := s.build(m)
		if err != nil {
			errs[i] = err
			continue
		}
		if c != nil && sent >= batchPerConn {
			closeConn(true)
		}
		if c == nil {
			if c, conn, err = s.connect(ctx); err != nil {
				errs[i] = err
				c = nil
				continue // se reintenta conectar con el siguiente mensaje
			}
			sent = 0
		}
		deadline := time.Now().Add(perMessageTimeout)
		if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
			deadline = dl
		}
		_ = conn.SetDeadline(deadline)
		err, broken := deliver(c, s.cfg.From, m.To, raw)
		errs[i] = err
		sent++
		if broken {
			closeConn(false)
		}
	}
	return errs
}

// build arma el MIME: multipart/related { multipart/alternative { texto, html }, imágenes }.
func (s *smtpSender) build(m Message) ([]byte, error) {
	if strings.ContainsAny(m.To, "\r\n") || strings.ContainsAny(m.Subject, "\r\n") {
		return nil, errors.New("encabezado inválido")
	}
	rel, alt := boundary(), boundary()
	var b bytes.Buffer
	from := s.cfg.From
	if s.cfg.FromName != "" {
		from = fmt.Sprintf("%s <%s>", mime.QEncoding.Encode("utf-8", s.cfg.FromName), s.cfg.From)
	}
	hdr := func(k, v string) { fmt.Fprintf(&b, "%s: %s\r\n", k, v) }
	hdr("From", from)
	hdr("To", m.To)
	hdr("Subject", mime.QEncoding.Encode("utf-8", m.Subject))
	hdr("Date", time.Now().Format(time.RFC1123Z))
	hdr("Message-ID", fmt.Sprintf("<%s@%s>", boundary(), domainOf(s.cfg.From)))
	hdr("MIME-Version", "1.0")
	hdr("Content-Type", fmt.Sprintf(`multipart/related; boundary="%s"`, rel))
	b.WriteString("\r\n")

	fmt.Fprintf(&b, "--%s\r\nContent-Type: multipart/alternative; boundary=\"%s\"\r\n\r\n", rel, alt)
	part := func(boundary, ctype, body string) {
		fmt.Fprintf(&b, "--%s\r\nContent-Type: %s\r\nContent-Transfer-Encoding: base64\r\n\r\n", boundary, ctype)
		writeBase64(&b, []byte(body))
	}
	part(alt, "text/plain; charset=utf-8", m.Text)
	part(alt, "text/html; charset=utf-8", m.HTML)
	fmt.Fprintf(&b, "--%s--\r\n", alt)

	for _, in := range m.Inline {
		fmt.Fprintf(&b, "--%s\r\nContent-Type: %s\r\nContent-Transfer-Encoding: base64\r\n", rel, in.ContentType)
		fmt.Fprintf(&b, "Content-ID: <%s>\r\nContent-Disposition: inline\r\n\r\n", in.CID)
		writeBase64(&b, in.Data)
	}
	fmt.Fprintf(&b, "--%s--\r\n", rel)
	return b.Bytes(), nil
}

func writeBase64(b *bytes.Buffer, data []byte) {
	enc := base64.StdEncoding.EncodeToString(data)
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n")
}

func boundary() string {
	buf := make([]byte, 12)
	_, _ = rand.Read(buf)
	return "vigia-" + hex.EncodeToString(buf)
}

func domainOf(addr string) string {
	if i := strings.LastIndex(addr, "@"); i >= 0 {
		return addr[i+1:]
	}
	return "vigia.local"
}
