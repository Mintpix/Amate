{
  description = "Amate — headless amated host + cross-platform MyGo client";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  };

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "x86_64-darwin"
        "aarch64-darwin"
      ];
      forAllSystems = nixpkgs.lib.genAttrs systems;
      pkgsFor = system: import nixpkgs { inherit system; };
    in
    {
      devShells = forAllSystems (
        system:
        let
          pkgs = pkgsFor system;
        in
        {
          # Lightweight headless dev shell: Go toolchain + lint + just + git.
          # No X11/Wayland/OpenGL GUI packages — amated and the builds run
          # fully headless on the host.
          default = pkgs.mkShellNoCC {
            name = "amate-dev";
            packages = with pkgs; [
              go
              gopls
              golangci-lint
              just
              gitMinimal
            ];
          };

          # Standalone Android build shell. Everything from `default` plus a
          # composed Android SDK/NDK and JDK 17. Enter with:
          #   nix develop .#android
          android =
            let
              androidPkgs = import nixpkgs {
                inherit system;
                config = {
                  allowUnfree = true;
                  android_sdk.accept_license = true;
                };
              };
              androidComposition = androidPkgs.androidenv.composeAndroidPackages {
                cmdLineToolsVersion = "8.0";
                platformToolsVersion = "37.0.3";
                buildToolsVersions = [ "35.0.0" ];
                platformVersions = [ "35" "36" ];
                includeNDK = true;
                ndkVersions = [ "26.3.11579264" ];
                includeEmulator = false;
                includeSources = false;
                includeSystemImages = false;
              };
              androidsdk = androidComposition.androidsdk;
            in
            androidPkgs.mkShellNoCC {
              name = "amate-android";
              packages =
                (with pkgs; [
                  go
                  gopls
                  golangci-lint
                  just
                  gitMinimal
                ])
                ++ [
                  androidPkgs.jdk17
                  androidsdk
                ];

              ANDROID_HOME = "${androidsdk}/libexec/android-sdk";
              ANDROID_SDK_ROOT = "${androidsdk}/libexec/android-sdk";
              ANDROID_NDK_ROOT = "${androidsdk}/libexec/android-sdk/ndk-bundle";
              JAVA_HOME = "${androidPkgs.jdk17.home}";

              shellHook = ''
                export PATH="$ANDROID_HOME/platform-tools:$PATH"
              '';
            };
        }
      );
    };
}
