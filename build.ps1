# Release build: <Out>\hermes.exe (requires administrator: TUN), the pinned
# sing-box, its license and a README, plus Hermes-<version>.zip of them next
# to <Out> to hand out (the version is internal/version's).
# Use another -Out while a build is running from build\release: its files
# are locked.
param([string]$Out = "build\release")
$ErrorActionPreference = "Stop"
Set-Location $PSScriptRoot

# The cores go into bin\ (not committed): downloaded from their GitHub
# releases when missing and checked against the pinned SHA-256.
$singBoxVersion = "1.14.11"
$singBoxSHA = (Select-String -Path internal\core\version.go -Pattern 'PinnedSHA256 = "([0-9a-f]{64})"').Matches[0].Groups[1].Value
$xrayTag = "26.12.22"
$xraySHA = "ae822a90c80378365c4656b6606b3f226d36aa7cd4c1255c37fb8f031fcab3eb"

function Get-Core([string]$Exe, [string]$Url, [string]$SHA, [hashtable]$Files) {
    if (Test-Path "bin\$Exe") { return }
    Write-Host "downloading $Url"
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
    $tmp = Join-Path ([IO.Path]::GetTempPath()) ("hermes-core-" + [guid]::NewGuid())
    New-Item -ItemType Directory $tmp | Out-Null
    try {
        Invoke-WebRequest $Url -OutFile "$tmp\core.zip" -UseBasicParsing
        Expand-Archive "$tmp\core.zip" "$tmp\x"
        foreach ($name in $Files.Keys) {
            $src = Get-ChildItem "$tmp\x" -Recurse -File -Filter $name | Select-Object -First 1
            if (-not $src) { throw "$name not found in $Url" }
            Copy-Item $src.FullName "bin\$($Files[$name])" -Force
        }
    } finally { Remove-Item $tmp -Recurse -Force }
    $got = (Get-FileHash "bin\$Exe" -Algorithm SHA256).Hash.ToLower()
    if ($got -ne $SHA) {
        Remove-Item "bin\$Exe"
        throw "bin\${Exe}: SHA-256 $got, expected $SHA"
    }
}
Get-Core "sing-box.exe" "https://github.com/SagerNet/sing-box/releases/download/v$singBoxVersion/sing-box-$singBoxVersion-windows-amd64.zip" `
    $singBoxSHA @{ "sing-box.exe" = "sing-box.exe"; "LICENSE" = "LICENSE" }
Get-Core "xray.exe" "https://github.com/XTLS/Xray-core/releases/download/v$xrayTag/Xray-windows-64.zip" `
    $xraySHA @{ "xray.exe" = "xray.exe"; "LICENSE" = "LICENSE-xray" }

$out = $Out
New-Item -ItemType Directory -Force $out | Out-Null
$hermesVersion = (Select-String -Path internal\version\version.go -Pattern 'const Version = "(\d+\.\d+\.\d+)"').Matches[0].Groups[1].Value
$zip = Join-Path (Split-Path $out -Parent) "Hermes-$hermesVersion.zip"

go run ./tools/genicon build\icon.png
go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64 --manifest gui --admin `
    --icon build\icon.png --product-name Hermes --file-description "Hermes proxy client" `
    --product-version $hermesVersion --file-version $hermesVersion `
    --out cmd\hermes\rsrc
if ($LASTEXITCODE) { throw "go-winres failed" }

go build -tags production -trimpath -ldflags "-H windowsgui -s -w" -o "$out\hermes.exe" ./cmd/hermes
if ($LASTEXITCODE) { throw "go build failed" }

# libcronet.dll is not shipped: only the naive protocol needs it, and Hermes
# refuses naive outbounds.
Copy-Item bin\sing-box.exe $out -Force
Copy-Item bin\LICENSE "$out\LICENSE-sing-box.txt" -Force
$version = (& bin\sing-box.exe version | Select-Object -First 1) -replace '^sing-box version ', ''
# Xray runs the servers sing-box can't dial (XHTTP)
Copy-Item bin\xray.exe $out -Force
Copy-Item bin\LICENSE-xray "$out\LICENSE-xray.txt" -Force
$xrayVersion = ((& bin\xray.exe version | Select-Object -First 1) -split ' ')[1]
@"
Hermes - proxy client for Windows on the sing-box core.

Run hermes.exe (it asks for administrator rights: the TUN mode needs them).
Keep sing-box.exe and xray.exe next to it (xray.exe runs XHTTP servers).
Hermes keeps everything in the "data" folder next to it: the servers and
settings (state.dat, readable only by your Windows user), lists, the window.
Moving to another folder: take "data" along.

If the internet stays blocked after Hermes was closed abnormally:
run "hermes.exe --unblock" or restart Windows.

sing-box $version is included unmodified, under the GNU GPL v3
(LICENSE-sing-box.txt). Source code of this exact version:
https://github.com/SagerNet/sing-box/tree/v$version

Xray $xrayVersion is included unmodified, under the Mozilla Public License 2.0
(LICENSE-xray.txt). Source code of this exact version:
https://github.com/XTLS/Xray-core/tree/v$xrayVersion

Tor is a trademark of The Tor Project (https://torproject.org); all rights
reserved. Hermes is not endorsed or sponsored by, or affiliated with, the
Tor Project: it only marks the servers that exit through the Tor network.

Country flags: country-flag-icons (https://github.com/catamphetamine/country-flag-icons),
built into hermes.exe, under the MIT license:

(The MIT License)

Copyright (c) 2020 @catamphetamine <purecatamphetamine@gmail.com>

Permission is hereby granted, free of charge, to any person obtaining
a copy of this software and associated documentation files (the
'Software'), to deal in the Software without restriction, including
without limitation the rights to use, copy, modify, merge, publish,
distribute, sublicense, and/or sell copies of the Software, and to
permit persons to whom the Software is furnished to do so, subject to
the following conditions:

The above copyright notice and this permission notice shall be
included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED 'AS IS', WITHOUT WARRANTY OF ANY KIND,
EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT.
IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY
CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT,
TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE
SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
"@ | Set-Content -Encoding utf8 "$out\README.txt"

Get-ChildItem $out -Filter libcronet.dll | Remove-Item -Force
Compress-Archive -Path "$out\hermes.exe", "$out\sing-box.exe", "$out\LICENSE-sing-box.txt", "$out\xray.exe", "$out\LICENSE-xray.txt", "$out\README.txt" `
    -DestinationPath $zip -Force
Write-Host "built $out\hermes.exe and $zip"
