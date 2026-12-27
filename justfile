# Amate task runner. Run `just` to list recipes.
# Use inside `nix develop` (or direnv) so go/just come from the flake.

default:
    @just --list

# Check the local tool environment (go, git, agy, pi).
doctor:
    go run ./cmd/amate doctor

# Run the full Go test suite, including headless ui.NewTester tests.
test:
    go test ./...

# Lint the whole module with golangci-lint (v2 config).
lint:
    golangci-lint run ./...

# Run the headless daemon in the foreground.
daemon *args:
    go run ./cmd/amated {{ args }}

# Build the headless daemon to bin/amated.
build-daemon:
    go build -o bin/amated ./cmd/amated

# Build the CLI to bin/amate.
build-cli:
    go build -o bin/amate ./cmd/amate

# Build the MyGo app for macOS (universal).
build-macos:
    go tool mygo build -platform darwin/universal

# Build the MyGo app for Windows (amd64).
build-windows:
    go tool mygo build -platform windows/amd64 -skip-installer

# Build the Android APK. Run inside `nix develop .#android`
# so ANDROID_HOME/ANDROID_NDK_ROOT/JAVA_HOME are set.
build-android:
    go tool mygo build -platform android -debug
