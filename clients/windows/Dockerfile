# Build crosscopypaste.exe and its installer without a Windows machine. From the repo root:
#   docker build -f clients/windows/Dockerfile -o dist .
# Produces dist/crosscopypaste.exe (portable) and dist/CrossCopyPaste-Setup-<version>.exe
FROM rust:1-slim-trixie AS build
RUN apt-get update \
 && apt-get install -y --no-install-recommends gcc-mingw-w64-x86-64 binutils-mingw-w64-x86-64 pkg-config libfontconfig-dev \
 && rm -rf /var/lib/apt/lists/* \
 && rustup target add x86_64-pc-windows-gnu
WORKDIR /src
COPY clients/windows/ .
RUN cargo test --locked --quiet \
 && cargo build --release --locked --target x86_64-pc-windows-gnu \
 && cp "$(find target/x86_64-pc-windows-gnu/release/build -name setup.ico | head -1)" setup.ico

FROM debian:trixie-slim AS installer
RUN apt-get update && apt-get install -y --no-install-recommends nsis && rm -rf /var/lib/apt/lists/*
WORKDIR /work
COPY --from=build /src/target/x86_64-pc-windows-gnu/release/crosscopypaste.exe /src/setup.ico /src/Cargo.toml ./
COPY clients/windows/installer/ installer/
COPY LICENSE ./MIT.txt
COPY clients/windows/LICENSING.txt clients/windows/COPYING ./
RUN { cat LICENSING.txt COPYING; printf '\n\n'; cat MIT.txt; } > LICENSE.txt
RUN VERSION="$(sed -n 's/^version = "\(.*\)"/\1/p' Cargo.toml | head -1)" \
 && mkdir /out \
 && makensis -V2 -NOCD -DVERSION="$VERSION" -DEXE=crosscopypaste.exe -DICON=setup.ico -DLICENSE=LICENSE.txt \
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
FROM build AS license-files
RUN mkdir /licenses \
 && cargo tree --locked --target x86_64-pc-windows-gnu -e normal --prefix none -f '{p}|{l}|{r}' \
    | sed 's/ (proc-macro)//; s/ (\*)$//' | grep -v '^crosscopypaste ' | sort -u > /licenses/crates.txt \
 && cut -d'|' -f1 /licenses/crates.txt | while read -r name version rest; do \
      src="$(ls -d /usr/local/cargo/registry/src/*/"$name-${version#v}" | head -1)"; \
      mkdir -p "/licenses/$name-${version#v}"; \
      find "$src" -maxdepth 2 -type f \( -iname 'license*' -o -iname 'copying*' -o -iname 'notice*' -o -path '*/LICENSES/*' \) -size -200k \
        -exec sh -c 'cp "$1" "$2/$(basename "$1")"' _ {} "/licenses/$name-${version#v}" \; ; \
    done

FROM scratch AS licenses
COPY --from=license-files /licenses/ /

FROM scratch
COPY --from=build /src/target/x86_64-pc-windows-gnu/release/crosscopypaste.exe /
COPY --from=installer /out/ /
