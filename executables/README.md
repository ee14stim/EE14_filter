# executables

Cross-platform compiled binaries for **ee14filter** (MP4 → MP3 audio converter
with loudness normalisation, filtering and compression).

## Folder layout

```
executables/
├── compile.bat          # Windows batch build script
├── compile.sh           # Bash build script (Linux / macOS)
├── README.md            # this file
├── windows/
│   ├── amd64/
│   │   └── ee14filter.exe   # Windows 64-bit
│   └── 386/
│       └── ee14filter.exe   # Windows 32-bit
├── linux/
│   ├── amd64/
│   │   └── ee14filter       # Linux 64-bit (x86_64)
│   ├── arm64/
│   │   └── ee14filter       # Linux ARM64 (Raspberry Pi 4 / 5, 64-bit OS)
│   └── arm/
│       └── ee14filter       # Linux ARM v7 (Raspberry Pi 3 / Zero, 32-bit)
└── macos/
    ├── amd64/
    │   └── ee14filter       # macOS Intel (x86_64)
    └── arm64/
        └── ee14filter       # macOS Apple Silicon (M1/M2/M3)
```

## Building from source

### Windows (run in PowerShell or cmd)

```bat
cd executables
compile.bat
```

Optionally pass the project root as an argument:

```bat
compile.bat "C:\path\to\ee14filter"
```

### Linux / macOS

```bash
cd executables
chmod +x compile.sh
./compile.sh
```

Or:

```bash
bash compile.sh /path/to/ee14filter
```

## Prerequisites

* Go toolchain (1.20+) installed and on `PATH`
* FFmpeg installed and on `PATH` (required at *runtime* by the compiled binaries)

## Runtime usage

Each binary accepts the same arguments as the Go source:

```
ee14filter [input.mp3] [options]
```

See the source (`../ee14filter.go`) for the full flag list.

## Cross-compilation notes

Go compiles to all target platforms from a single machine — no cross-compiler
toolchain is needed. The scripts set `GOOS` / `GOARCH` (and `GOARM` for 32-bit
ARM) before invoking `go build`.

* `windows/amd64`  → `GOOS=windows GOARCH=amd64`
* `windows/386`    → `GOOS=windows GOARCH=386`
* `linux/amd64`    → `GOOS=linux   GOARCH=amd64`
* `linux/arm64`    → `GOOS=linux   GOARCH=arm64`   (Raspberry Pi 4/5, 64-bit)
* `linux/arm`      → `GOOS=linux   GOARCH=arm GOARM=7` (Raspberry Pi 3/Zero)
* `macos/amd64`    → `GOOS=darwin  GOARCH=amd64`   (macOS Intel)
* `macos/arm64`    → `GOOS=darwin  GOARCH=arm64`   (macOS Apple Silicon)


