package main

import (
	"github.com/coder/websocket"
	"github.com/gabriel-vasile/mimetype"
	"github.com/go-chi/chi/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/minio/minio-go/v7"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pressly/goose/v3"
	"github.com/skip2/go-qrcode"
	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"
	"google.golang.org/protobuf/proto"
)

// References keep the §5 modules in go.mod until the package that owns each one imports it.
var (
	_ = pgx.ErrNoRows
	_ = chi.NewRouter
	_ = websocket.StatusNormalClosure
	_ = mimetype.Detect
	_ = qrcode.Medium
	_ = draw.Src
	_ = webp.Decode
	_ = proto.Marshal
	_ = uuid.Nil
	_ = cmp.Diff
	_ = goose.DialectPostgres
	_ *minio.Client
	_ *mcp.Server
	_ *errgroup.Group
	_ singleflight.Group
)
