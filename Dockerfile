# syntax=docker/dockerfile:1
FROM golang:1.25-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-buildvcs=false
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go vet ./... && go test ./... && go build -trimpath -ldflags="-s -w" -o /out/vpsdash . \
 && mkdir -p /out/panel-data /out/agent-data /out/run \
 && chown 65532:10001 /out/panel-data && chmod 0700 /out/panel-data /out/agent-data

# One static binary, nothing else: no shell, no package manager.
FROM scratch
COPY --from=build /out/vpsdash /vpsdash
# CA bundle: the panel makes outbound HTTPS calls (Google OAuth/APIs, OmniRoute);
# without it Go fails with "x509: certificate signed by unknown authority".
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build --chown=65532:10001 /out/panel-data /var/lib/vpsdash-panel
COPY --from=build /out/agent-data /var/lib/vpsdash-agent
COPY --from=build /out/run /run/vpsdash
ENTRYPOINT ["/vpsdash"]
