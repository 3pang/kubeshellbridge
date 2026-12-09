# syntax=docker/dockerfile:1

# Docker Hub 上的 golang、debian 经 DaoCloud 公开镜像拉取。
ARG BASE_REGISTRY=m.daocloud.io/docker.io/library

FROM ${BASE_REGISTRY}/golang:1.26-bookworm AS build
WORKDIR /src
# proxy.golang.org 在国内常常无法访问。模块走 goproxy.cn，校验和走 sum.golang.google.cn。
ENV GOPROXY=https://goproxy.cn,direct \
    GOSUMDB=sum.golang.google.cn
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY web ./web
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w" -o /out/kubeshellgate ./cmd/kubeshellgate

FROM ${BASE_REGISTRY}/debian:bookworm-slim AS tools
ARG TARGETARCH
ARG KUBECTL_VERSION=v1.32.2
ARG HELM_VERSION=v3.16.4
RUN sed -i \
      -e 's|deb.debian.org|mirrors.aliyun.com|g' \
      -e 's|security.debian.org|mirrors.aliyun.com|g' \
      /etc/apt/sources.list.d/debian.sources \
 && apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl tar \
 && curl -fsSL -o /kubectl "https://files.m.daocloud.io/dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/${TARGETARCH}/kubectl" \
 && curl -fsSL -o /helm.tgz "https://files.m.daocloud.io/get.helm.sh/helm-${HELM_VERSION}-linux-${TARGETARCH}.tar.gz" \
 && tar -xzf /helm.tgz -C /tmp \
 && mv "/tmp/linux-${TARGETARCH}/helm" /helm \
 && chmod 755 /kubectl /helm \
 && rm -rf /var/lib/apt/lists/* /helm.tgz

FROM ${BASE_REGISTRY}/debian:bookworm-slim
RUN sed -i \
      -e 's|deb.debian.org|mirrors.aliyun.com|g' \
      -e 's|security.debian.org|mirrors.aliyun.com|g' \
      /etc/apt/sources.list.d/debian.sources \
 && apt-get update \
 && apt-get install -y --no-install-recommends bash ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd --gid 65532 ksg \
 && useradd --uid 65532 --gid 65532 --no-create-home --home-dir /data/home --shell /bin/bash ksg \
 && mkdir -p /opt/kubeshellgate /data \
 && chown 65532:65532 /data
COPY --from=build /out/kubeshellgate /usr/local/bin/kubeshellgate
COPY --from=tools /kubectl /usr/local/bin/kubectl
COPY --from=tools /helm /usr/local/bin/helm
COPY shell/shell-integration.bash /opt/kubeshellgate/shell-integration.bash
RUN chmod 755 /usr/local/bin/kubeshellgate /usr/local/bin/kubectl /usr/local/bin/helm \
 && chmod 644 /opt/kubeshellgate/shell-integration.bash
USER 65532:65532
ENV HOME=/data/home \
    DATA_DIR=/data \
    LISTEN_ADDR=:8080 \
    SHELL_RC=/opt/kubeshellgate/shell-integration.bash
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/kubeshellgate"]
