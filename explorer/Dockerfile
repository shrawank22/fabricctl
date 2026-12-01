# fabric-explorer image: web UI (React) + API server (Go), built from the fabricctl repo root:
#   docker build -f explorer/Dockerfile -t fabricctl/explorer:<version> .
FROM node:22.22.3-alpine@sha256:e58326d0d441090181ac150dc2078d3e2cf6a0d42e809aebba3ef5880935ffdd AS web
WORKDIR /web
COPY explorer/web/package.json explorer/web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY explorer/web/ ./
RUN npm run build

FROM golang:1.26.7-bookworm@sha256:e8c859f5632dcfde7b32d2012b4351728f6437930887c2f6a91ea242459e5514 AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /fabric-explorer ./cmd/fabric-explorer

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=server /fabric-explorer /fabric-explorer
COPY --from=web /web/dist /web
EXPOSE 8090
ENTRYPOINT ["/fabric-explorer", "-web", "/web", "-listen", ":8090"]
