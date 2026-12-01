# Pinned builder; the result is a static binary on an empty base image.
FROM golang:1.26.7-bookworm@sha256:e8c859f5632dcfde7b32d2012b4351728f6437930887c2f6a91ea242459e5514 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /chaincode .

FROM scratch
COPY --from=build /chaincode /chaincode
USER 65532:65532
EXPOSE 9999
ENTRYPOINT ["/chaincode"]
