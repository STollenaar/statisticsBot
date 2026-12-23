FROM chromedp/headless-shell:160.0.8195.45

# fonts-noto-color-emoji: the base image ships only DejaVu, which has no emoji
# coverage, so unicode emoji in chart axis labels rendered as tofu boxes. Custom
# guild emoji are drawn as images instead and do not need this.
RUN apt update && apt install -y ca-certificates fonts-noto-color-emoji \
    && rm -rf /var/lib/apt/lists/*

ARG KIND
# Built by CI with `go run ./tools/duckdb-ext build/duckdb_extensions quack httpfs`,
# against the same DuckDB version and platform the binary links.
ARG EXTENSIONS=build/duckdb_extensions

COPY ${KIND} app

# The read-only DuckDB server (QUACK_LISTEN) loads quack and httpfs, which are
# not built into the driver. Shipped here so the container never downloads code
# at runtime, and left root-owned so the app can load but not replace them.
COPY ${EXTENSIONS} /opt/duckdb_extensions
ENV DUCKDB_EXTENSION_DIRECTORY=/opt/duckdb_extensions

RUN chmod +x app

ENTRYPOINT ["/app"]