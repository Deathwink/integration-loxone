.PHONY: package test
package:
	mkdir -p dist/bin
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/bin/driver .
	cp driver.json dist/
	install -m 644 "$$(go list -m -f '{{.Dir}}' github.com/gorilla/websocket)/LICENSE" dist/bin/LICENSE-websocket
	install -m 644 "$$(go list -m -f '{{.Dir}}' github.com/icholy/digest)/LICENSE" dist/bin/LICENSE-digest
	root="$$(go env GOROOT)"; if test ! -f "$$root/LICENSE"; then root="$$root/.."; fi; install -m 644 "$$root/LICENSE" dist/bin/LICENSE-Go
	COPYFILE_DISABLE=1 tar -czf dist/loxone.tar.gz -C dist driver.json bin
	tar -tvzf dist/loxone.tar.gz

test:
	go vet ./...
	go test -race ./...
