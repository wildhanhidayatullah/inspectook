GO ?= go
COMPOSE ?= docker compose

.PHONY: help fmt vet test check build clean up down ps logs

help: ## Show available development commands
	@awk 'BEGIN {printf "\nUsage:\n  make \033[36m<target>\033[0m\n\nTargets:\n";} \
	/^[a-zA-Z0-9_-]+:.*## / { \
		split($$0, parts, ":.*## "); \
		target = parts[1]; \
		desc = parts[2]; \
		printf "  \033[36m%-18s\033[0m %s\n", target, desc; \
	}' $(MAKEFILE_LIST)

fmt: ## Format Go source files
	$(GO) fmt ./...

vet: ## Run Go static analysis
	$(GO) vet ./...

test: ## Run Go tests
	$(GO) test ./...

check: fmt vet test ## Run formatting, vet, and tests

build: ## Build the application entrypoints into bin/
	mkdir -p bin
	$(GO) build -o bin/dashboard ./cmd/dashboard
	$(GO) build -o bin/receiver ./cmd/receiver
	$(GO) build -o bin/migrate ./cmd/migrate
	$(GO) build -o bin/healthcheck ./cmd/healthcheck

clean: ## Remove generated build artifacts
	rm -rf bin

up: ## Build and start the local Docker Compose stack
	$(COMPOSE) up --build -d

down: ## Stop the local stack without deleting persistent data
	$(COMPOSE) down

ps: ## Show Docker Compose service status
	$(COMPOSE) ps

logs: ## Follow logs from the core services
	$(COMPOSE) logs -f dashboard receiver db
