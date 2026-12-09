FROM golang:1.24-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/loadtest ./cmd/loadtest

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/loadtest /usr/local/bin/loadtest
COPY scenarios/ /scenarios/
ENTRYPOINT ["/usr/local/bin/loadtest"]
CMD ["suite", "--dir", "/scenarios", "--out", "/tmp/results"]

