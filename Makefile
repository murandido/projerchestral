VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: check demo build-arm64 build-amd64 clean

check: ## formatação, análise e testes
	test -z "$$(gofmt -l .)"
	go vet ./...
	go test -race ./...

demo: ## painel com projetos de mentira em http://localhost:8090
	go run ./cmd/demo

build-arm64 build-amd64: build-%:
	CGO_ENABLED=0 GOOS=linux GOARCH=$* go build -trimpath -ldflags '$(LDFLAGS)' -o dist/projerchestral-linux-$* ./cmd/projerchestral

clean:
	rm -rf dist
