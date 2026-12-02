# Zappaz

API de WhatsApp auto-hospedada. Um binário Go serve a API, o WebSocket, o MCP, a documentação OpenAPI e a interface React.

O comportamento de referência é o [zappaz-lite](https://github.com/viiniolliveira/zappaz-lite) no commit `7a3f9b71e9cd384d8c8098319dfd8ce26d6d2718`. O plano de implementação está em `docs/IMPLEMENTATION_PLAN.md`.

## Ferramentas

- Go `1.27.4` (`go 1.26.0` no `go.mod`, toolchain `go1.27.4`)
- Bun 1.4.x
- Docker, para o PostgreSQL 17 e a imagem
- `ffmpeg` e `ffprobe`
- gcc ou clang, para `go test -race`
- sqlc v1.31.1
- golangci-lint v2.15.0
- govulncheck v1.10.0 (`golang.org/x/vuln`)

```bash
# sqlc: binário oficial. `go install` precisa de um compilador C por causa do parser de PostgreSQL.
curl -fsSL -o /tmp/sqlc.tar.gz https://github.com/sqlc-dev/sqlc/releases/download/v1.31.1/sqlc_1.31.1_linux_amd64.tar.gz
tar -C "$(go env GOPATH)/bin" -xzf /tmp/sqlc.tar.gz sqlc

go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
go install golang.org/x/vuln/cmd/govulncheck@v1.10.0
```

A imagem `sqlc/sqlc:1.31.1` é a alternativa quando o binário não pode ser instalado.

## Desenvolvimento

```bash
cp .env.example .env
make dev-db
make dev
```

`make check` gera o código, roda o linter e os testes.
