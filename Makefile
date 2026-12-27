include .env
export

.PHONY: up down migrate migrate-down migrate-status sqlc proto api worker ml web test notebook

up:       ; docker compose up -d postgres redis
down:     ; docker compose down
migrate:  ; goose -dir api/db/migrations postgres "$$DATABASE_URL" up
sqlc:     ; cd api && sqlc generate
proto:    ; buf generate
api:      ; cd api && go run ./cmd/api
worker:   ; cd api && go run ./cmd/worker
ml:       ; cd ml && uv run python -m cfcoach_ml.serve
notebook: ; cd ml && PYTHONPATH= uv run jupyter lab
web:      ; cd web && npm run dev
test:     ; cd api && go test ./... && cd ../ml && uv run pytest && cd ../web && npm test