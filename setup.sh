#!/usr/bin/env sh
set -e

MIN_MAJOR=1
MIN_MINOR=21

need_go() {
    if ! command -v go >/dev/null 2>&1; then
        return 0
    fi
    version=$(go version | sed 's/go version go\([0-9]*\.[0-9]*\).*/\1/')
    major=$(echo "$version" | cut -d. -f1)
    minor=$(echo "$version" | cut -d. -f2)
    if [ "$major" -gt "$MIN_MAJOR" ]; then return 1; fi
    if [ "$major" -eq "$MIN_MAJOR" ] && [ "$minor" -ge "$MIN_MINOR" ]; then return 1; fi
    return 0
}

install_go_macos() {
    echo "→ Installing Go via Homebrew..."
    if ! command -v brew >/dev/null 2>&1; then
        echo "→ Homebrew not found. Installing Homebrew first..."
        /bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"
    fi
    brew install go
}

install_go_linux() {
    distro=""
    if [ -f /etc/os-release ]; then
        distro=$(. /etc/os-release && echo "$ID")
    fi
    case "$distro" in
        ubuntu|debian)
            echo "→ Installing Go via apt..."
            sudo apt-get update -qq
            sudo apt-get install -y golang-go
            ;;
        *)
            echo "Could not install Go automatically on this Linux distribution."
            echo "Please install Go 1.${MIN_MINOR}+ from: https://golang.org/dl/"
            exit 1
            ;;
    esac
}

if need_go; then
    echo "→ Go 1.${MIN_MINOR}+ not found. Installing..."
    os=$(uname -s)
    case "$os" in
        Darwin) install_go_macos ;;
        Linux)  install_go_linux ;;
        *)
            echo "Unsupported OS: $os"
            echo "Please install Go 1.${MIN_MINOR}+ from: https://golang.org/dl/"
            exit 1
            ;;
    esac
else
    echo "✓ Go already installed: $(go version)"
fi

echo ""
echo "✓ Ready. Run: go run ."
