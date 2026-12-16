build:
	go build -o vigild ./cmd/vigild

run:
	go run ./cmd/vigild --config vigild.yaml

dry-run:
	go run ./cmd/vigild --config vigild.yaml --dry-run

vet:
	go vet ./...
