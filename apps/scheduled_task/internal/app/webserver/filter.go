package webserver

import (
	"net/http"

	yukino "github.com/hangtiancheng/yukino.go/libs/yukino_http"
)

func CorsHandler() yukino.Middleware {
	return func(ctx *yukino.Context, next func()) {
		ctx.Set("Access-Control-Allow-Origin", "*")
		ctx.Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS")
		ctx.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Requested-With")
		ctx.Set("Access-Control-Max-Age", "600")
		if ctx.Method == http.MethodOptions {
			ctx.SetStatus(http.StatusNoContent)
			return
		}
		next()
	}
}
