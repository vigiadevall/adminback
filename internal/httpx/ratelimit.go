package httpx

import (
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RateLimit limita las peticiones por IP en una ventana de tiempo (en memoria, por
// instancia). Pensado para rutas públicas como el pedido de códigos: corta en seco a
// quien insiste (incluidos alias o correos que no existen) antes de tocar la base de datos.
func RateLimit(max int, window time.Duration) Middleware {
	type hit struct {
		start time.Time
		n     int
	}
	var mu sync.Mutex
	hits := map[string]*hit{}
	lastSweep := time.Now()
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := ClientIP(r)
			now := time.Now()
			mu.Lock()
			if now.Sub(lastSweep) > window { // limpieza de ventanas vencidas
				for k, h := range hits {
					if now.Sub(h.start) > window {
						delete(hits, k)
					}
				}
				lastSweep = now
			}
			h := hits[ip]
			if h == nil || now.Sub(h.start) > window {
				h = &hit{start: now}
				hits[ip] = h
			}
			h.n++
			over, retry := h.n > max, window-now.Sub(h.start)
			mu.Unlock()
			if over {
				w.Header().Set("Retry-After", strconv.Itoa(int(retry.Seconds())+1))
				Error(w, http.StatusTooManyRequests, "Demasiados intentos desde esta conexión. Espera unos minutos.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ClientIP: primera IP de X-Forwarded-For (proxy del front o de Vercel) o la del socket.
func ClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if ip := strings.TrimSpace(strings.Split(xff, ",")[0]); ip != "" {
			return ip
		}
	}
	if ip := strings.TrimSpace(r.Header.Get("X-Real-IP")); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
