FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0

ARG DEV_USER=developer
ARG USER_UID=1000
ARG USER_GID=1000
ARG MISE_VERSION=2026.12.7

ENV DEBIAN_FRONTEND=noninteractive

# Use security updates from Debian stable. Exact apt revisions rotate out of the archive.
# hadolint ignore=DL3008
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        bash \
        build-essential \
        ca-certificates \
        curl \
        git \
        jq \
        openssh-client \
        pkg-config \
        ripgrep \
        unzip \
        xz-utils \
    && rm -rf /var/lib/apt/lists/*

# Create an unprivileged development user.
RUN groupadd --non-unique --gid "${USER_GID}" "${DEV_USER}" \
    && useradd \
        --uid "${USER_UID}" \
        --gid "${USER_GID}" \
        --create-home \
        --shell /bin/bash \
        "${DEV_USER}"

# Docker copies directory ownership into new, empty authentication volumes.
RUN install -d -o "$DEV_USER" -g "$DEV_USER" /workspace /claude-state \
    /home/$DEV_USER/.codex /home/$DEV_USER/.coderabbit

USER ${DEV_USER}
ENV HOME=/home/${DEV_USER}
ENV PATH="${HOME}/.local/bin:${HOME}/.local/share/mise/shims:${PATH}"

RUN curl -fsSL https://mise.run -o /tmp/mise-install \
    && MISE_VERSION="${MISE_VERSION}" sh /tmp/mise-install \
    && rm /tmp/mise-install

ARG SFW_BOOTSTRAP_SECONDS=180
COPY dev/bootstrap-sfw.sh /tmp/bootstrap-sfw.sh
# The global Node runs agent tools. The project selects its application runtime.
RUN mise use --global node@26.14 just@1.59.0 uv@0.13.15 npm:sfw@2.0.6 \
    && mise exec -- bash /tmp/bootstrap-sfw.sh \
    && mise exec -- sfw npm install --global --prefix "$HOME/.local" \
        @openai/codex@0.177.4 @anthropic-ai/claude-code@2.1.346 \
    && mise reshim

RUN curl -fsSL https://cli.coderabbit.ai/install.sh -o /tmp/cr-install \
    && CODERABBIT_VERSION=0.9.9 sh /tmp/cr-install </dev/null \
    && rm /tmp/cr-install \
    && coderabbit --version

WORKDIR /workspace
ENV MISE_TRUSTED_CONFIG_PATHS=/workspace
ENV MISE_OVERRIDE_CONFIG_FILENAMES=mise.toml GIT_NO_REPLACE_OBJECTS=1
COPY --chown=${USER_UID}:${USER_GID} mise.toml ./
# Login shells reset PATH on Debian.
RUN mise install \
    && echo "export PATH=\"\$HOME/.local/share/mise/shims:\$PATH\"" >> "$HOME/.profile"
ENV GOTOOLCHAIN=local
RUN mise exec -- sfw go install golang.org/x/vuln/cmd/govulncheck@v1.11.0 \
    && GOBIN="$HOME/.local/bin" mise exec -- sfw go install github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0 \
    && CGO_ENABLED=0 GOBIN="$HOME/.local/bin" mise exec -- sfw go install \
    -tags 'no_clickhouse no_libsql no_mssql no_mysql no_sqlite3 no_vertica no_ydb no_duckdb' \
    github.com/pressly/goose/v3/cmd/goose@v3.30.2
COPY --chown=${USER_UID}:${USER_GID} go.mod go.sum* ./
RUN mise exec -- sfw go mod download all
COPY --chown=${USER_UID}:${USER_GID} web/package*.json ./web/
RUN mise exec -- sfw npm --prefix web ci --ignore-scripts --no-audit --no-fund
# Playwright pins the matching Chromium revision in the web lockfile.
USER root
RUN web/node_modules/.bin/playwright install-deps chromium
# Bounded PDF structural validation.
# hadolint ignore=DL3008
RUN apt-get update && apt-get install -y --no-install-recommends qpdf util-linux && rm -rf /var/lib/apt/lists/*
USER ${DEV_USER}
RUN mise exec -- sfw web/node_modules/.bin/playwright install --only-shell chromium
CMD ["sleep", "infinity"]
