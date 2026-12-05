# Backend

O servidor é um binário Go (`zappaz`) com chi, pgx e PostgreSQL. A configuração, as migrations e os comandos ficam na raiz do repositório.

## Setup

```bash
cp .env.example .env
make dev-db
make dev
```

URL local padrão: `http://localhost:3001`. O frontend de desenvolvimento fica em `http://localhost:5173`.

## Limpeza no logout e na exclusão de sessão

Somente logout explícito, desconexão informada pelo WhatsApp e exclusão de sessão limpam histórico e a pasta ou o prefixo de mídias. Quedas temporárias, erros transitórios, reinícios e limite de QR preservam mensagens e arquivos. Logout mantém cadastro, contatos e conversas internas; exclusão remove cadastro e dados relacionados. Contratos HTTP estão na [API](api.md#exclusão-definitiva-de-sessão).

A limpeza de mídia usa o driver configurado, mesmo quando a persistência está desativada. O prefixo da sessão termina em `/`, para não apagar outra sessão de nome parecido no S3.

Gravações de mídia e a limpeza da sessão não se sobrepõem. O banco é removido depois dos arquivos; uma falha preserva os metadados para repetir. Logout não informa sucesso quando a limpeza falha.

## Tarefas de background e retenção

As tarefas rodam dentro do processo, sem cron do sistema operacional. Limpeza de mensagens, reconciliação de mídias órfãs, limpeza de logs de webhook e atualização de fotos executam na virada de cada hora. Cada tarefa espera a própria operação terminar antes de começar outra da mesma classe.

A retentativa de exclusão de mídias de conversas roda ao iniciar e a cada minuto, sem sobrepor a execução inicial. A revalidação da autorização do WebSocket mantém o intervalo de 15 segundos.

`MESSAGE_RETENTION_DAYS` e `WEBHOOK_LOG_RETENTION_DAYS` controlam a retenção em dias (padrões: 90 e 1). Cada variável aceita `off` para desativar a sua limpeza automática, sem afetar exclusões explícitas, reconciliação de arquivos órfãos ou atualização de fotos. Valores inválidos impedem a inicialização. Consulte [configuração de retenção](environment.md#retenção-automática).

## Fotos de perfil

Fotos da própria sessão e dos contatos permanecem como URLs externas do WhatsApp, sem arquivos locais. Ao conectar e na rotina horária, o servidor atualiza somente a foto da própria sessão. Fotos de contatos são consultadas sob demanda pelos cards visíveis de conversas com mensagens, com cache persistido de uma hora; não há varredura geral de contatos. Consulte [fotos de contatos](chat/contacts.md#fotos-de-perfil).

Alterações são persistidas antes das notificações de invalidação das sessões ou do chat. URLs ausentes e respostas 404 removem a foto; falhas temporárias preservam a URL anterior. O logout explícito ou informado pelo WhatsApp limpa a URL da foto da sessão. Quedas temporárias preservam-na.

## Documentação de domínio

Contratos da [API de integração](api.md) são separados dos domínios do [chat](chat/README.md):

- [Contatos](chat/contacts.md): agenda e identidade PN/LID.
- [Conversas](chat/conversations.md): visibilidade, paginação, leitura e exclusão.
- [Etiquetas](chat/labels.md): catálogo e vínculos.
- [Mensagens](chat/messages.md): normalização, ingestão, envio e revogação.
- [Mídias](chat/media.md): upload, FFmpeg, persistência e downloads.
- [Realtime e sync](chat/realtime.md): eventos, reconciliação e diagnóstico de conflitos.

A conexão compartilhada e as invalidações globais estão em [realtime da aplicação](realtime.md). Payloads externos permanecem em [webhooks](webhook-payloads.md).

## Variáveis

```env
CLIENT_SECRET=change-me
DATABASE_URL=postgresql://postgres:postgres@localhost:5432/postgres
```

Em produção, configure também `APP_URL` com origem HTTPS pública. Veja [ambiente](environment.md).

`internal/config` carrega e valida as variáveis uma vez. O restante do processo lê `config`, sem consultar o ambiente de novo. Erros de configuração nomeiam a variável e nunca o valor. Em desenvolvimento, um `.env` na raiz entra na carga; variáveis já definidas no ambiente vencem.

## Comandos

```bash
make dev          # API em :3001 e Vite em :5173
make build        # frontend embutido e binário em bin/zappaz
make size         # make build e falha se o binário tiver 40 MB ou mais
make check        # geração, lint e testes
./bin/zappaz migrate
./bin/zappaz create-admin
./bin/zappaz healthcheck
```

Migrations usam goose e ficam em `internal/db/migrations`. `zappaz serve` as aplica antes de aceitar tráfego. Não há seed destrutivo no startup.

## Estrutura

```text
cmd/zappaz/          # serve, migrate, create-admin, healthcheck, version
internal/
├── app/             # composição e desligamento
├── auth/            # sessão, API Key, guards
├── config/
├── db/              # migrations e consultas sqlc
├── events/          # barramento em processo
├── httpapi/         # rotas, limites e cabeçalhos
├── jobs/
├── realtime/        # WebSocket /api/ws
└── web/             # SPA embutida
```

## Logs seguros

O processo usa `slog`. A saída vai para stdout. Retenção e rotação pertencem ao ambiente de execução, não a arquivos criados pela aplicação.

Logs operacionais não incluem credenciais, corpos de mensagem, QR codes nem dados pessoais. URLs em logs ficam reduzidas à origem. Os registros de entrega de webhooks persistidos no banco são um recurso funcional separado desses logs; consulte [retenção](environment.md#retenção-automática).
