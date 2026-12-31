module github.com/hangtiancheng/yukino.go/libs/yukino_http

go 1.27.5

replace (
	github.com/hangtiancheng/yukino.go/libs/yukino_cache => ../yukino_cache
	// github.com/hangtiancheng/yukino.go/libs/yukino_http => ../yukino_http
	github.com/hangtiancheng/yukino.go/libs/yukino_orm => ../yukino_orm
	github.com/hangtiancheng/yukino.go/libs/yukino_rpc => ../yukino_rpc
)
