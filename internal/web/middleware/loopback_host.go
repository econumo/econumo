package middleware

import "net/http"

// LoopbackHost admits only requests addressed to this machine's loopback
// origin on the given port. A DNS-rebinding page reaches 127.0.0.1 under its
// own hostname, so the Host header is the only thing that tells it apart.
func LoopbackHost(port string) func(http.Handler) http.Handler {
	allowed := map[string]bool{
		"127.0.0.1:" + port: true,
		"localhost:" + port: true,
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !allowed[r.Host] {
				w.WriteHeader(http.StatusMisdirectedRequest)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
