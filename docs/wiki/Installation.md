# Installation

- Go: `go install github.com/hbenali/gmxtrans/cmd/gmxtrans@latest`
- Binary: download the archive for your platform from the GitHub releases page and verify it against `checksums.txt`.
- Docker: `docker run -v $PWD/gmxtrans.json:/gmxtrans.json:ro ghcr.io/hbenali/gmxtrans -config /gmxtrans.json`

Validate a file with `gmxtrans -config gmxtrans.json -check`.
