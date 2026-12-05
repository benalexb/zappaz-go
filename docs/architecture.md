# Arquitetura

O Zappaz é um binário Go que serve a API, o WebSocket, o MCP, a documentação OpenAPI e a interface React. O WhatsApp entra pela biblioteca [whatsmeow](https://github.com/tulir/whatsmeow).

```mermaid
flowchart TD
    User[Usuário] --> Frontend[Frontend React/Vite]
    Frontend --> API[Servidor Go]
    MCPClient[Cliente MCP] -->|Streamable HTTP /mcp| API
    API --> Postgres[(PostgreSQL)]
    API --> WhatsApp[WhatsApp via whatsmeow]
    API --> Webhooks[Webhooks externos]
    Frontend -->|WebSocket /api/ws| API
    API -->|opt-in| Media[Disco privado ou S3]
```

As tabelas `whatsmeow_*` guardam o estado de pareamento. O restante do produto fica nas tabelas da aplicação, no mesmo PostgreSQL e no mesmo pool.

## Servidor

O comando `zappaz serve` carrega a configuração, abre o pool, aplica as migrations, sobe o HTTP e o WebSocket em `/api/ws`. Não há segundo processo para o realtime.

O servidor autentica a conexão, publica eventos depois do commit e revalida o acesso antes de entregar. Eventos não são replay durável; o estado volta pelas consultas HTTP. Miniaturas ficam no banco independentemente da persistência do arquivo. O armazenamento de mídia é desativado por padrão; quando ativo, usa disco ou S3.

Responsabilidades principais:

- autenticação por cookie e API Key;
- gerenciamento de usuários;
- gerenciamento de sessões WhatsApp;
- envio de mensagens;
- configuração de webhooks;
- persistência em PostgreSQL;
- publicação de eventos e logs em tempo real;
- ferramentas MCP no mesmo processo, autenticadas por sessão.

Pacotes principais em `internal/`:

```text
internal/
├── app/
├── auth/
├── chat/
├── config/
├── db/
├── events/
├── httpapi/
├── jobs/
├── mcp/
├── media/
├── openapi/
├── outbound/
├── realtime/
├── sessions/
├── wa/
├── webhooks/
└── web/
```

## Frontend

O frontend fica em `web/` (`src/`, `public/`, `vite.config.ts`). O build vai para `internal/web/dist`. Em seguida, `internal/web/precompress` troca por uma cópia gzip cada arquivo que encolhe pelo menos 5%, e o binário embute o resultado. O servidor envia a cópia gzip a quem aceita `gzip` em `Accept-Encoding` e descomprime para os demais clientes.

Responsabilidades principais:

- interface administrativa;
- autenticação via cookie HttpOnly;
- listagem e operação de sessões;
- visualização de webhooks e logs;
- uma conexão WebSocket (`@/lib/realtime-socket`) na área autenticada para invalidações, chat e logs.

Estrutura principal:

```text
web/src/
├── atoms/
├── components/
├── lib/
├── pages/
└── services/
```

## Banco de dados

PostgreSQL 17 no desenvolvimento. As migrations são goose, em `internal/db/migrations`. As consultas são sqlc, em `internal/db/dbq`. Não há ORM.

`docker/docker-compose.dev.yml` sobe só o banco local. A imagem de produção inclui `ffmpeg` e o healthcheck `zappaz healthcheck`.

## Comunicação frontend/backend

- O frontend usa URLs relativas na mesma origem da API; o desenvolvimento usa o proxy do Vite para a porta 3001.
- Requisições autenticadas usam credentials/cookies.
- Logs em tempo real compartilham o WebSocket da área autenticada, na mesma origem da API, sem variável de frontend. Consulte [Realtime](realtime.md).

Os contratos da [API de integração](api.md) são separados da documentação do [chat por domínio](chat/README.md): contatos, conversas, etiquetas, mensagens, mídias e realtime/sincronização. Os guias de frontend e backend descrevem a estrutura técnica, sem duplicar as regras de cada domínio.
