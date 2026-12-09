# One-command workflow. Run `make help` to list targets.
SHELL := /bin/bash
COMPOSE := docker compose
URL ?= http://localhost:8080

.DEFAULT_GOAL := help

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}'

.env:
	cp .env.example .env
	@echo "Created .env from .env.example (change POSTGRES_PASSWORD!)"

sandboxes: ## Build the Python + C++ sandbox images
	docker build -t judge-sandbox-python:latest ./sandboxes/python
	docker build -t judge-sandbox-cpp:latest ./sandboxes/cpp

up: .env sandboxes ## Build everything and start the stack
	$(COMPOSE) up -d --build
	@echo ""
	@echo "  Open $(URL)"

prod: .env sandboxes ## Start in PRODUCTION mode (website baked into the nginx image)
	$(COMPOSE) -f docker-compose.yml -f docker-compose.prod.yml up -d --build
	@echo ""
	@echo "  Production stack is running on port $$(grep '^HTTP_PORT' .env | cut -d= -f2)"

down: ## Stop the stack (keeps data volumes)
	$(COMPOSE) down

clean: ## Stop the stack AND delete all volumes (DB + logs)
	$(COMPOSE) down -v

ps: ## Show container status
	$(COMPOSE) ps

logs: ## Follow API + nginx logs
	$(COMPOSE) logs -f api nginx

alerts: ## Follow the Vector sidecar's HTTP error alerts
	$(COMPOSE) logs -f log-shipper

test: .env ## Run the end-to-end security + judging smoke tests
	set -a; . ./.env; set +a; ./scripts/smoke-test.sh $(URL)

size: ## Show image sizes (the API should be < 20 MB)
	@docker images --format 'table {{.Repository}}\t{{.Tag}}\t{{.Size}}' | grep -E 'REPOSITORY|judge'

psql: ## Open a psql shell in the database container
	$(COMPOSE) exec postgres sh -c 'psql -U "$$POSTGRES_USER" -d "$$POSTGRES_DB"'

access-log: ## Show the last 10 JSON access-log lines from the named volume
	docker run --rm -v isolated-code-judge_nginx_logs:/logs:ro alpine tail -n 10 /logs/access.log

lint: ## Lint Dockerfiles with hadolint
	@for f in api/Dockerfile sandboxes/*/Dockerfile; do echo "== $$f"; docker run --rm -i hadolint/hadolint < $$f; done

scan: ## Scan the API image for CVEs with Trivy
	docker run --rm -v /var/run/docker.sock:/var/run/docker.sock aquasec/trivy:latest image --severity HIGH,CRITICAL isolated-code-judge-api:latest

.PHONY: help sandboxes up prod down clean ps logs alerts test size psql access-log lint scan
