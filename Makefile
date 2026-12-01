BINARY_NAME ?= full_card
MAIN_PACKAGE ?= ./cmd/api
BUILD_DIR ?= bin
GOFLAGS ?= -trimpath
LDFLAGS ?= -s -w
DOCKER_COMPOSE ?= docker compose
AIR_VERSION ?= v1.67.4

.DELETE_ON_ERROR:

help: ## Show available targets
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "%-18s %s\n", $$1, $$2}'

all: verify ## Run all verification checks and build the application

verify: fmt-check vet test-race build ## Run formatting, vet, race-enabled tests, and build

build: ## Build the application binary
	@mkdir -p $(BUILD_DIR)
	@go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o $(BUILD_DIR)/$(BINARY_NAME) $(MAIN_PACKAGE)

run: ## Run the application
	@go run $(MAIN_PACKAGE)

migrate: ## Apply database migrations
	@go run $(MAIN_PACKAGE) -migrate

fmt: ## Format all Go source files
	@gofmt -w cmd internal

fmt-check: ## Verify Go source formatting
	@files=$$(gofmt -l cmd internal); \
	if [ -n "$$files" ]; then \
		echo "Go files need formatting:"; \
		echo "$$files"; \
		exit 1; \
	fi

vet: ## Run go vet
	@go vet ./...

tidy: ## Tidy Go module dependencies
	@go mod tidy

test: ## Run the test suite
	@go test ./... -v

test-race: ## Run tests with race detection and coverage
	@go test ./... -race -cover

itest: ## Run database integration tests
	@go test ./internal/database -v

coverage: ## Generate coverage report
	@go test ./... -coverprofile=coverage.out
	@go tool cover -func=coverage.out

docker-build: ## Build Docker images
	@$(DOCKER_COMPOSE) build

docker-run: ## Start the application and database with Docker Compose
	@$(DOCKER_COMPOSE) up --build

docker-detach: ## Start the application and database in the background
	@$(DOCKER_COMPOSE) up --build --detach

docker-down: ## Stop Docker Compose services
	@$(DOCKER_COMPOSE) down --remove-orphans

docker-logs: ## Follow Docker Compose logs
	@$(DOCKER_COMPOSE) logs --follow

install-air: ## Install the pinned air live-reload tool
	@go install github.com/air-verse/air@$(AIR_VERSION)

watch: ## Run the application with live reload
	@if command -v air >/dev/null 2>&1; then \
		air; \
	else \
		echo "air is not installed. Run 'make install-air' first."; \
		exit 1; \
	fi

clean: ## Remove generated binaries and coverage files
	@rm -rf $(BUILD_DIR) coverage.out main api

.PHONY: help all verify build run migrate fmt fmt-check vet tidy test test-race itest coverage docker-build docker-run docker-detach docker-down docker-logs install-air watch clean
