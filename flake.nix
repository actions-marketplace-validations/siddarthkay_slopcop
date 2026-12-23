{
  description = "SlopCop — fail the build when a change ships unreviewed AI slop";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs = { self, nixpkgs, flake-utils }:
    flake-utils.lib.eachDefaultSystem (system:
      let
        pkgs = import nixpkgs { inherit system; };

        version = "2.0.0";

        slopcop = pkgs.buildGoModule {
          pname = "slopcop";
          inherit version;
          src = ./.;

          # Run `nix build` once and paste the hash it reports. It changes only
          # when go.sum does.
          vendorHash = null;

          ldflags = [
            "-s"
            "-w"
            "-X github.com/siddarthkay/slopcop/internal/version.Version=${version}"
          ];

          meta = with pkgs.lib; {
            description = "Fail the build when a change ships unreviewed AI slop";
            homepage = "https://github.com/siddarthkay/slopcop";
            license = licenses.mit;
            mainProgram = "slopcop";
          };
        };

        # The linters SlopCop delegates structure to. Pinning them here is the
        # point: the verdict on a repository should depend on the code, not on
        # which version of golangci-lint happened to be on the runner.
        linters = [
          pkgs.golangci-lint
          pkgs.ruff
          pkgs.semgrep
          pkgs.nodejs_22
          pkgs.git
        ];

        # The eslint config SlopCop ships, laid out where the adapter looks for
        # it. Its plugins are installed by the shell hook below, because they
        # are not all in nixpkgs and vendoring an npm lock into a flake is more
        # ceremony than this earns.
        eslintConfig = pkgs.runCommand "slopcop-eslint-config" { } ''
          mkdir -p $out/share/slopcop
          cp ${./internal/adapters/embed/eslint.config.mjs} $out/share/slopcop/eslint.config.mjs
        '';

        toolchain = pkgs.symlinkJoin {
          name = "slopcop-toolchain-${version}";
          paths = linters ++ [ eslintConfig slopcop ];
        };
      in
      {
        packages = {
          default = slopcop;
          inherit slopcop toolchain;

          # A container with the binary and every linter, for CI and for the
          # App deployment. `nix build .#image && docker load < result`.
          image = pkgs.dockerTools.buildLayeredImage {
            name = "slopcop";
            tag = version;
            contents = [ toolchain pkgs.cacert pkgs.bash pkgs.coreutils ];
            config = {
              Entrypoint = [ "${slopcop}/bin/slopcop" ];
              Env = [
                "SSL_CERT_FILE=${pkgs.cacert}/etc/ssl/certs/ca-bundle.crt"
                "SLOPCOP_TOOLCHAIN=${toolchain}"
              ];
              ExposedPorts."3000/tcp" = { };
            };
          };
        };

        apps.default = flake-utils.lib.mkApp { drv = slopcop; };

        devShells.default = pkgs.mkShell {
          packages = linters ++ [
            pkgs.go_1_23
            pkgs.gopls
            pkgs.gotools
            pkgs.delve
          ];

          # eslint and its plugins live under the cache directory rather than in
          # the store, because they are npm packages and this flake would need a
          # lock file and a fixed-output hash to build them properly. The
          # adapter finds them through SLOPCOP_TOOLCHAIN either way.
          shellHook = ''
            export SLOPCOP_TOOLCHAIN="''${SLOPCOP_TOOLCHAIN:-$HOME/.cache/slopcop/toolchain}"
            export SLOPCOP_ESLINT_CONFIG="$SLOPCOP_TOOLCHAIN/share/slopcop/eslint.config.mjs"

            if [ ! -x "$SLOPCOP_TOOLCHAIN/bin/eslint" ]; then
              echo "slopcop: installing eslint and its plugins into $SLOPCOP_TOOLCHAIN"
              mkdir -p "$SLOPCOP_TOOLCHAIN/share/slopcop"
              npm install --silent --prefix "$SLOPCOP_TOOLCHAIN" \
                eslint@10 eslint-plugin-sonarjs@4 eslint-plugin-unicorn@81 typescript-eslint@8 typescript@5 \
                || echo "slopcop: eslint install failed; the eslint adapter will be skipped"
              ln -sf "$SLOPCOP_TOOLCHAIN/node_modules/.bin/eslint" "$SLOPCOP_TOOLCHAIN/bin/eslint" 2>/dev/null || true
            fi
            cp -f ${./internal/adapters/embed/eslint.config.mjs} "$SLOPCOP_TOOLCHAIN/share/slopcop/eslint.config.mjs" 2>/dev/null || true
            export NODE_PATH="$SLOPCOP_TOOLCHAIN/lib/node_modules:$SLOPCOP_TOOLCHAIN/node_modules"

            echo "slopcop dev shell. Run: go test ./... && go run ./cmd/slopcop doctor"
          '';
        };

        checks.default = slopcop;
      });
}
