FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/manager ./cmd

FROM prom/prometheus:v3.17.0 AS promtool

FROM golang:1.27 AS devcontainer
ARG TARGETARCH
ARG CONTROLLER_GEN_VERSION=v0.23.0
ARG GOLANGCI_LINT_VERSION=v2.16.0
ARG HELM_VERSION=v4.3.3
ARG KIND_VERSION=v0.33.0
ARG KUBECTL_VERSION=v1.37.4

RUN apt-get update && apt-get install -y --no-install-recommends \
    bash-completion \
    jq \
    less \
    locales \
    openssh-client \
    sudo \
    && rm -rf /var/lib/apt/lists/*

RUN sed -i 's/^# *\(en_US.UTF-8 UTF-8\)/\1/' /etc/locale.gen && locale-gen
ENV LANG=en_US.UTF-8

COPY --from=promtool /bin/promtool /usr/local/bin/promtool

RUN GOBIN=/usr/local/bin go install "sigs.k8s.io/controller-tools/cmd/controller-gen@${CONTROLLER_GEN_VERSION}" \
    && rm -rf /root/.cache /go/pkg/mod/cache

RUN arch="${TARGETARCH:-$(dpkg --print-architecture)}" \
    && curl -fsSL --connect-timeout 20 --retry 5 --retry-delay 2 --retry-all-errors \
        -o /tmp/golangci-lint.tar.gz \
        "https://github.com/golangci/golangci-lint/releases/download/${GOLANGCI_LINT_VERSION}/golangci-lint-${GOLANGCI_LINT_VERSION#v}-linux-${arch}.tar.gz" \
    && tar -xzf /tmp/golangci-lint.tar.gz -C /usr/local/bin --strip-components=1 "golangci-lint-${GOLANGCI_LINT_VERSION#v}-linux-${arch}/golangci-lint" \
    && rm -f /tmp/golangci-lint.tar.gz

RUN arch="${TARGETARCH:-$(dpkg --print-architecture)}" \
    && curl -fsSL --connect-timeout 20 --retry 5 --retry-delay 2 --retry-all-errors \
        -o /tmp/helm.tar.gz \
        "https://get.helm.sh/helm-${HELM_VERSION}-linux-${arch}.tar.gz" \
    && tar -xzf /tmp/helm.tar.gz -C /usr/local/bin --strip-components=1 "linux-${arch}/helm" \
    && rm -f /tmp/helm.tar.gz

RUN arch="${TARGETARCH:-$(dpkg --print-architecture)}" \
    && curl -fsSL --connect-timeout 20 --retry 5 --retry-delay 2 --retry-all-errors \
        -o /usr/local/bin/kind \
        "https://github.com/kubernetes-sigs/kind/releases/download/${KIND_VERSION}/kind-linux-${arch}" \
    && chmod +x /usr/local/bin/kind

RUN arch="${TARGETARCH:-$(dpkg --print-architecture)}" \
    && curl -fsSL --connect-timeout 20 --retry 5 --retry-delay 2 --retry-all-errors \
        -o /usr/local/bin/kubectl \
        "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/${arch}/kubectl" \
    && chmod +x /usr/local/bin/kubectl

RUN groupadd --gid 1000 vscode \
    && useradd --uid 1000 --gid vscode --shell /bin/bash --create-home vscode \
    && echo "vscode ALL=(ALL) NOPASSWD:ALL" > /etc/sudoers.d/vscode \
    && chmod 0440 /etc/sudoers.d/vscode \
    && chown -R vscode:vscode /go

RUN echo 'export PATH="/go/bin:/usr/local/go/bin:$PATH"' > /etc/profile.d/go.sh

USER vscode

RUN printf '\n%s\n' \
    'alias k=kubectl' \
    'source <(kubectl completion bash)' \
    'complete -o default -F __start_kubectl k' \
    >> /home/vscode/.bashrc

WORKDIR /workspace

FROM gcr.io/distroless/static-debian13:nonroot AS runtime
LABEL org.opencontainers.image.source=https://github.com/shanurwan/cnpg-restore-check
LABEL org.opencontainers.image.description="Scheduled restore checks for CloudNativePG backups"
LABEL org.opencontainers.image.licenses=Apache-2.0
COPY --from=build /out/manager /manager
USER 65532:65532
ENTRYPOINT ["/manager"]
