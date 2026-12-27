.PHONY: deps ui dev build lint test package
deps:
	go mod download
	npm --prefix frontend ci --ignore-scripts
ui:
	npm --prefix frontend run build
dev: ui
	go run ./core/cmd/distantgaze -storage system
build: ui
	go build -o build/ ./core/cmd/distantgaze
lint: ui
	go vet ./...
	npm --prefix frontend run typecheck
test: ui
	go test ./...
	npm --prefix frontend test
package: ui
	node packaging/package.mjs

.PHONY: candidates
candidates: ui
	node packaging/package.mjs --all
