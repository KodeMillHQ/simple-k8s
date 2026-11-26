.PHONY: db api ui dev

db:
	docker compose -f docker-compose.dev.yml up -d postgres

api:
	cd backend && DATABASE_URL=postgres://k8seditor:k8seditor@localhost:5432/k8seditor?sslmode=disable go run ./cmd/server

ui:
	cd frontend && npm run dev

dev: db
	@echo "Run 'make api' and 'make ui' in separate terminals"
.PHONY: test e2e
test:
	cd backend && go test ./...

# End-to-end GitOps tests need a DISPOSABLE cluster (they install CRDs and create
# namespaces). Example:  make e2e KUBECONFIG_E2E=/path/to/throwaway-kubeconfig
e2e:
	cd backend && E2E_KUBECONFIG=$(KUBECONFIG_E2E) go test -tags e2e ./internal/gitops/ -count=1 -timeout 300s

.PHONY: up down build logs
up:    ## run the full stack in Docker (needs a filled-in .env)
	docker compose up -d --build

down:
	docker compose down

build:
	docker compose build

logs:
	docker compose logs -f
