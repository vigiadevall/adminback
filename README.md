# adminback

Backend del panel de administración de Vigía (Go `net/http` + `pgx`). Mismo patrón que
backprofile y backhse: tablas propias en el esquema **`admin`** de la misma base Postgres.

## Estructura

```
api/index.go              función serverless de Vercel (todas las rutas)
cmd/server                servidor local / Docker (puerto 8082)
cmd/migrate               aplica las migraciones (en Vercel, en cada despliegue)
internal/config           variables de entorno (.env)
internal/db               conexión pgx y migraciones embebidas (migrations/*.sql)
internal/httpx            JSON, errores de base de datos y middlewares (CORS, logs, recover)
internal/handlers         rutas y controladores (un archivo por recurso; se registran en app.go)
internal/bootstrap        arma la app para servidor y serverless
```

## Uso local

```bash
cp .env.example .env      # completa DATABASE_URL, etc.
go run ./cmd/server       # http://localhost:8082/health
```

Sin `DATABASE_URL` arranca igual: `/health` responde y las rutas con base de datos dan 503.

## Agregar un controlador

1. Crea `internal/handlers/<recurso>.go` con sus handlers.
2. Regístralos en `Routes()` (`internal/handlers/app.go`); usa `withDB(...)` si necesitan base de datos.
3. Si necesita tablas, agrega `internal/db/migrations/00N_<nombre>.sql` (se aplica una sola vez, en orden).

## Rutas actuales

| Ruta | Descripción |
|---|---|
| `GET /health`, `GET /api/health` | estado del servicio y de la base de datos |
| `POST /api/auth/request-code` | `{login}` alias o correo → envía un código de 6 dígitos (vence en 15 min) |
| `POST /api/auth/verify` | `{login, code}` → abre la sesión (cookie httpOnly de 5 días) |
| `GET /api/auth/me`, `POST /api/auth/logout` | sesión actual / cerrar sesión |
| `GET/POST /api/users`, `PUT /api/users/{id}` | usuarios del panel (solo tipo Admin) |
| `GET /api/clients`, `GET /api/clients/{id}` | clientes (cualquier usuario con sesión) |
| `POST /api/clients`, `PUT /api/clients/{id}` | crear / editar clientes (Admin y Power) |
| `GET /api/admin/settings` | ejemplo con base de datos (`admin.settings`, solo Admin) |

El primer Admin se crea al migrar con `ADMIN_SEED_NAME`, `ADMIN_SEED_ALIAS` y `ADMIN_SEED_EMAIL`
(solo si aún no hay usuarios).
