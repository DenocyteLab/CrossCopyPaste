# Build crosscopypaste.exe and its installer without a Windows machine. From the repo root:
#   docker build -f clients/windows/Dockerfile -o dist .
# Produces dist/crosscopypaste.exe (portable), dist/CrossCopyPaste-Setup-<version>.exe
# and dist/licenses.txt (the licenses of the crates in them).
FROM rust:1-slim-trixie@sha256:391b75c3f92c9be38199a8c5b93a4e05394f1b33e288aac99f327706f918a578 AS build
RUN apt-get update \
 && apt-get install -y --no-install-recommends gcc-mingw-w64-x86-64 binutils-mingw-w64-x86-64 pkg-config libfontconfig-dev \
 && rm -rf /var/lib/apt/lists/* \
 && rustup target add x86_64-pc-windows-gnu
WORKDIR /src
COPY clients/windows/ .
# The licenses of the crates in the app: for the Credits page
# (scripts/licenses.py, from the licenses target below), and to ship with the
# app (notices.sh: inside the exe, and next to it when installed).
RUN cargo fetch --locked \
 && mkdir /licenses \
 && cargo tree --locked --target x86_64-pc-windows-gnu -e normal --prefix none -f '{p}|{l}|{r}' \
    | sed 's/ (proc-macro)//; s/ (\*)$//' | grep -v '^crosscopypaste ' | sort -u > /licenses/crates.txt \
 && cut -d'|' -f1 /licenses/crates.txt | while read -r name version rest; do \
      src="$(ls -d /usr/local/cargo/registry/src/*/"$name-${version#v}" | head -1)"; \
      mkdir -p "/licenses/$name-${version#v}"; \
      find "$src" -maxdepth 2 -type f \( -iname 'license*' -o -iname 'copying*' -o -iname 'notice*' -o -path '*/LICENSES/*' \) -size -200k \
        -exec sh -c 'cp "$1" "$2/$(basename "$1")"' _ {} "/licenses/$name-${version#v}" \; ; \
    done \
 && sh notices.sh /licenses > notices.txt
# load_config: Windows then looks for the exe's DLLs in System32 only
# (src/load_config.rs).
RUN cargo test --locked --quiet \
 && CCOPY_NOTICES=/src/notices.txt cargo build --release --locked --target x86_64-pc-windows-gnu \
 && cargo run --locked --quiet --example load_config -- target/x86_64-pc-windows-gnu/release/crosscopypaste.exe \
 && cp "$(find target/x86_64-pc-windows-gnu/release/build -name setup.ico | head -1)" setup.ico

FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS installer
RUN apt-get update && apt-get install -y --no-install-recommends nsis && rm -rf /var/lib/apt/lists/*
WORKDIR /work
COPY --from=build /src/target/x86_64-pc-windows-gnu/release/crosscopypaste.exe /src/setup.ico /src/Cargo.toml /src/notices.txt ./
COPY clients/windows/installer/ installer/
COPY LICENSE ./MIT.txt
COPY clients/windows/LICENSING.txt clients/windows/COPYING ./
RUN { cat LICENSING.txt COPYING; printf '\n\n'; cat MIT.txt; } > LICENSE.txt
RUN VERSION="$(sed -n 's/^version = "\(.*\)"/\1/p' Cargo.toml | head -1)" \
 && mkdir /out \
 && makensis -V2 -NOCD -DVERSION="$VERSION" -DEXE=crosscopypaste.exe -DICON=setup.ico -DLICENSE=LICENSE.txt -DNOTICES=notices.txt \
      -DOUTFILE="/out/CrossCopyPaste-Setup-$VERSION.exe" installer/installer.nsi

# Pictures of the window, to review the UI without Windows (Inter stands in
# for Segoe UI):  docker build -f clients/windows/Dockerfile --target snapshots -o shots .
FROM build AS shots
RUN apt-get update \
 && apt-get install -y --no-install-recommends fonts-inter fonts-jetbrains-mono fonts-dejavu-core \
 && rm -rf /var/lib/apt/lists/* \
 && CCOPY_SNAPSHOT_DIR=/shots cargo test --locked --quiet snapshots -- --ignored

FROM scratch AS snapshots
COPY --from=shots /shots/ /

# The licenses of the crates in the app, for the Credits page (scripts/licenses.py):
#   docker build -f clients/windows/Dockerfile --target licenses -o licenses .
FROM scratch AS licenses
COPY --from=build /licenses/ /

# Known vulnerabilities in the crates (RustSec's database), as a check:
#   docker build -f clients/windows/Dockerfile --target audit .
FROM rust:1-slim-trixie@sha256:391b75c3f92c9be38199a8c5b93a4e05394f1b33e288aac99f327706f918a578 AS audit
RUN cargo install cargo-audit --locked --version 0.23.0 --quiet
WORKDIR /src
COPY clients/windows/Cargo.toml clients/windows/Cargo.lock ./
RUN cargo audit

# What `docker build -o dist` gives without --target: the last stage. Keep it
# last, with every other stage above it, or a release gets no exe.
FROM scratch
COPY --from=build /src/target/x86_64-pc-windows-gnu/release/crosscopypaste.exe /
COPY --from=build /src/notices.txt /licenses.txt
COPY --from=installer /out/ /
