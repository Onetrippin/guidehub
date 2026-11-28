# guidehub
«Умный Город» - инклюзивный гид с интеллектуальным планированием маршрутов

Серверный запуск описан в [инструкции по развёртыванию](deploy/SERVER.md).

## Go services

Use Go 1.27.4 and golangci-lint 2.15.0. The `toolchain` directive lets Go download the pinned Go toolchain when needed. Install golangci-lint from its official v2.15.0 release. Dependencies are pinned by `go.mod` and `go.sum`.

Run the checks from the repository root:

```sh
go test ./...
go build ./services/...
golangci-lint run ./...
```

Start each service in a separate terminal; their default ports are accounts `8081`, catalog `8082`, routing `8083`, and accessibility `8084`. Each serves `GET /healthz`.

```sh
go run ./services/accounts/cmd/accounts
go run ./services/catalog/cmd/catalog
go run ./services/routing/cmd/routing
go run ./services/accessibility/cmd/accessibility
```
