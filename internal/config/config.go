// Package config lee la configuración de adminback desde variables de entorno (.env en local).
package config

import (
	"errors"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	Port string
	// Conexión directa (migraciones). Las tablas viven en el esquema "admin".
	DatabaseURL string
	// Conexión a través del pooler (recomendada en serverless). Vacía = usa DatabaseURL.
	DatabasePooledURL string
	DBMaxConns        int
	// Aplicar migraciones al arrancar. En Vercel es false: se migra con `go run ./cmd/migrate`.
	MigrateOnStart bool
	// Serverless indica que corre como función de Vercel (VERCEL=1).
	Serverless  bool
	CORSOrigins []string
	// Secreto del panel (mínimo 32 caracteres): firma de las cookies de sesión y de los códigos.
	JWTSecret []byte

	// Correo saliente (SMTP) para los códigos de acceso. Vacíos = envío deshabilitado.
	SMTPHost     string
	SMTPPort     int
	MailFrom     string
	MailPassword string
	MailFromName string

	// Cookie de sesión solo por HTTPS (por defecto sí en Vercel; en local, no).
	CookieSecure bool
	// Solo en local: escribir el código de acceso en el log si el correo no está configurado.
	DevLogCodes bool

	// Clave para cifrar las credenciales de las bases de los clientes (32 bytes en base64).
	CredentialsKey string

	// Primer administrador (se crea al migrar si aún no hay usuarios).
	SeedAdminName  string
	SeedAdminAlias string
	SeedAdminEmail string
}

func Load() (*Config, error) {
	_ = godotenv.Load()
	c := &Config{
		Port:        env("PORT", "8082"),
		DatabaseURL: firstNonEmpty(os.Getenv("DATABASE_URL"), os.Getenv("POSTGRES_URL")),
		JWTSecret:   []byte(strings.TrimSpace(os.Getenv("JWT_SECRET"))),
	}
	for _, o := range strings.Split(env("CORS_ORIGINS", "http://localhost:3001"), ",") {
		if o = strings.TrimSpace(o); o != "" {
			c.CORSOrigins = append(c.CORSOrigins, o)
		}
	}
	c.Serverless = os.Getenv("VERCEL") == "1"
	c.DatabasePooledURL = strings.TrimSpace(os.Getenv("DATABASE_URL_POOLED"))
	c.DBMaxConns = envInt("DB_MAX_CONNS", map[bool]int{true: 3, false: 10}[c.Serverless])
	c.MigrateOnStart = env("MIGRATE_ON_START", map[bool]string{true: "false", false: "true"}[c.Serverless]) == "true"
	if len(c.JWTSecret) < 32 {
		return nil, errors.New("JWT_SECRET es requerido (mínimo 32 caracteres)")
	}
	c.SMTPHost = env("SMTP_HOST", "smtp.gmail.com")
	c.SMTPPort = envInt("SMTP_PORT", 587)
	c.MailFrom = strings.TrimSpace(os.Getenv("SEND_EMAIL"))
	c.MailPassword = os.Getenv("PASSEMAIL")
	c.MailFromName = env("MAIL_FROM_NAME", "Vigía")
	c.CookieSecure = env("COOKIE_SECURE", map[bool]string{true: "true", false: "false"}[c.Serverless]) == "true"
	c.DevLogCodes = !c.Serverless && os.Getenv("DEV_LOG_CODES") == "true"
	c.CredentialsKey = strings.TrimSpace(os.Getenv("CREDENTIALS_KEY"))
	c.SeedAdminName = strings.TrimSpace(os.Getenv("ADMIN_SEED_NAME"))
	c.SeedAdminAlias = strings.TrimSpace(os.Getenv("ADMIN_SEED_ALIAS"))
	c.SeedAdminEmail = strings.TrimSpace(os.Getenv("ADMIN_SEED_EMAIL"))
	return c, nil
}

// RuntimeDatabaseURL: la conexión que usa la app para atender peticiones.
func (c *Config) RuntimeDatabaseURL() string {
	if c.DatabasePooledURL != "" {
		return c.DatabasePooledURL
	}
	return c.DatabaseURL
}

// UsesPooler indica si la app va a través de un pooler en modo transacción.
func (c *Config) UsesPooler() bool { return c.DatabasePooledURL != "" }

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil && v > 0 {
		return v
	}
	return def
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
