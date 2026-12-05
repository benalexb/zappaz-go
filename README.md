# Zappaz

API de WhatsApp auto-hospedada. Um binário Go serve a API, o WebSocket, o MCP, a documentação OpenAPI e a interface React.

O Zappaz usa a biblioteca [whatsmeow](https://github.com/tulir/whatsmeow) e não é afiliado, autorizado ou endossado pelo WhatsApp ou pela Meta. A integração não usa a API oficial do WhatsApp e pode sofrer mudanças ou interrupções. Avalie os termos aplicáveis, a privacidade dos dados e o risco de restrição da conta antes de usar o serviço.

## Funcionalidades

- Sessões WhatsApp via whatsmeow.
- Mensagens de texto, imagem, vídeo, áudio, documento, contato e localização.
- Webhooks e logs ao vivo pelo WebSocket compartilhado da interface.
- Autenticação por cookie HttpOnly e API Keys globais ou restritas à sessão.
- PostgreSQL, com migrations goose e consultas sqlc.
- PWA instalável, com aviso de atualização e tela de conexão indisponível ([detalhes](docs/frontend.md#pwa-e-instalação)).
- MCP em `/mcp` ([configuração](docs/mcp.md)).
- SDK TypeScript: [@zappaz/zappaz-lite-sdk](https://www.npmjs.com/package/@zappaz/zappaz-lite-sdk) ([guia](docs/sdk.md)).

## Estrutura

```text
zappaz-go/
├── cmd/zappaz/           # binário
├── internal/             # API, auth, realtime, banco
├── web/                  # React 19 + Vite
├── docker/               # PostgreSQL de desenvolvimento e imagem
├── docs/
└── Makefile
```

## Setup local

Pré-requisitos: Go 1.27, Bun 1.4.x, Docker e gcc ou clang.

```bash
cp .env.example .env
```

Gere `CLIENT_SECRET` com `openssl rand -hex 32` e defina `ADMIN_EMAIL` e `ADMIN_PASSWORD` (8 a 128 caracteres). Confirme `DATABASE_URL`. Não use os valores de exemplo em produção.

```bash
make dev-db
make dev
```

Acesse `http://localhost:5173` e entre com o administrador do `.env`. A API responde em `http://localhost:3001` (`GET /health`). O frontend usa a mesma origem, com proxy local. Não há variáveis de ambiente de frontend.

No primeiro startup sem usuários, o processo cria o administrador. Reinícios seguintes preservam a senha alterada na interface. Para recuperar o acesso, veja [deploy](docs/deployment.md).

## Comandos

```bash
make dev          # API e Vite
make dev-db       # PostgreSQL 17
make check        # geração, lint e testes
make build        # binário em bin/zappaz, com a interface embutida
make size         # make build e falha se o binário tiver 40 MB ou mais
make docker       # imagem
```

`./bin/zappaz` também aceita `migrate`, `create-admin`, `healthcheck` e `version`.

### Testes fora do CI

Dois testes ficam atrás de build tags e não rodam no `make check` nem no CI.

```bash
# Carga: 60 s em uma sessão e 60 s em quatro sessões ao mesmo tempo (meta de 1.000/s no total)
go test -tags load -run TestInboundHandle -v -timeout 10m ./internal/testutil/load

# WhatsApp real: pareia uma sessão nova, troca mensagem e voto em enquete com outra conta, e faz logout
ZAPPAZ_TEST_DATABASE_URL='postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable' \
ZAPPAZ_WA_PEER=5511999999999 \
go test -tags whatsapp -run TestWhatsApp -v -timeout 10m ./internal/wa
```

O teste de WhatsApp pula quando uma das duas variáveis falta. Use somente contas de teste, nunca um número pessoal. Ele imprime o QR como texto e grava um PNG em um diretório temporário; escaneie em "Aparelhos conectados" no telefone de teste. Depois, responda à mensagem e vote na enquete pelo telefone de `ZAPPAZ_WA_PEER`. Cada etapa espera até 2 minutos. Se o teste falhar depois do pareamento, ele tenta fazer logout para não deixar um aparelho conectado no telefone.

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
curl -fsSL -o /tmp/sqlc.tar.gz https://github.com/sqlc-dev/sqlc/releases/download/v1.31.1/sqlc_1.31.1_linux_amd64.tar.gz
tar -C "$(go env GOPATH)/bin" -xzf /tmp/sqlc.tar.gz sqlc

go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
go install golang.org/x/vuln/cmd/govulncheck@v1.10.0
```

A imagem `sqlc/sqlc:1.31.1` é a alternativa quando o binário não pode ser instalado.
