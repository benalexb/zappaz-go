# Deploy

O Zappaz é um binário estático. Em desenvolvimento o Vite fica separado; em produção o mesmo processo serve a interface e a API.

## Desenvolvimento

Pré-requisitos: Go, Bun, Docker e um compilador C para `go test -race`.

```bash
cp .env.example .env
make dev-db
make dev
```

`make dev-db` sobe PostgreSQL 17 em `127.0.0.1:5432` com usuário, senha e banco `postgres`. Não há gateway de banco. `make dev-db-down` para o serviço e preserva o volume.

`make dev` sobe a API em `http://localhost:3001` e o Vite em `http://localhost:5173`. O proxy do Vite encaminha `/api`, `/admin`, `/mcp`, `/health`, `/docs` e `/openapi.json`.

O primeiro startup com banco vazio cria o administrador a partir de `ADMIN_EMAIL` e `ADMIN_PASSWORD`. Depois, altere a senha pela interface. Para recuperar o acesso, configure a nova senha, ative `ADMIN_RESET_PASSWORD=true` e reinicie; em seguida remova a flag. Não há seed destrutivo.

## Imagem

`make docker` constrói a imagem de produção com `docker/Dockerfile`. O Compose de produção está em `docker/docker-compose.prod.yml`. O de desenvolvimento já está em `docker/docker-compose.dev.yml`. A imagem final é Alpine, com `ffmpeg`, `ffprobe`, certificados e o usuário não-root `zappaz`. O healthcheck é `zappaz healthcheck`: `GET http://127.0.0.1:$PORT/health` com timeout de 3 segundos, sem `curl`, e `start_period` de 30 segundos.

```text
APP_ENV=production
PORT=3001
MEDIA_STORAGE_PATH=/app/storage/media
```

`zappaz serve` aplica as migrations antes de aceitar tráfego. O `.env` não entra na imagem. Segredos vêm do ambiente do orquestrador.

A imagem de runtime inclui `ffmpeg` porque o envio de áudio e vídeo converte mídia no processo.

## Produção

Use HTTPS na frente da porta 3001. `APP_URL` é a origem pública, sem caminho. `CLIENT_SECRET` assina o cookie de sessão e os cursores; gere com `openssl rand -hex 32` e não o troque sem invalidar sessões.

O Compose de produção usa PostgreSQL 17, a rede interna `backend`, a rede externa `dokploy-network`, volume para mídia e o healthcheck `zappaz healthcheck` com `start_period` de 30 segundos. `APP_ENV` é `production`. `DATABASE_URL` é montada com `POSTGRES_PASSWORD`. Não defina `MASTERPASS`.

### Docker sem Compose (banco externo)

Fora do Compose, informe `DATABASE_URL` completa de um PostgreSQL acessível pelo container. `localhost` dentro do container é o próprio container.

Cookies de sessão em produção usam `HttpOnly` e `Secure`. A CSP, `X-Frame-Options: DENY`, `nosniff` e a política de referenciador saem do próprio servidor. O WebSocket fica na mesma origem.

## Recuperação do administrador

`ADMIN_RESET_PASSWORD=true` com `ADMIN_EMAIL` de um administrador existente e uma nova `ADMIN_PASSWORD` redefine só essa senha, revoga os logins dessa conta e preserva sessões WhatsApp. Remova a flag depois. Enquanto estiver ativa, todo reinício repete o reset.

`zappaz create-admin` cria um administrador adicional e rejeita email já existente.
