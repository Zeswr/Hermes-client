The cores Hermes runs (not committed). `build.ps1` downloads them here when
missing and checks their SHA-256:

- `sing-box.exe` and `LICENSE`: sing-box 1.14.1 (sing-box-1.14.1-windows-amd64.zip
  from github.com/SagerNet/sing-box/releases)
- `xray.exe` and `LICENSE-xray`: Xray-core 26.11.9 (Xray-windows-64.zip from
  github.com/XTLS/Xray-core/releases), for XHTTP servers

The sing-box SHA-256 is in `internal/core/version.go`, Xray's in `build.ps1`.
Updating a core: replace the files, update the versions and hashes, run
`go test -tags integration ./...`.
