FROM golang:1.27 AS builder

WORKDIR /src

ARG VERSION=dev
ARG COMMIT=none

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
    -ldflags "-s -w -X github.com/nadarallen/hostpulse/internal/buildinfo.Version=${VERSION} -X github.com/nadarallen/hostpulse/internal/buildinfo.Commit=${COMMIT}" \
    -o /out/hostpulse ./cmd/hostpulse

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=builder /out/hostpulse /usr/local/bin/hostpulse

USER nonroot:nonroot
EXPOSE 9877

ENTRYPOINT ["/usr/local/bin/hostpulse"]
# Listens on 127.0.0.1:9877 by default.
# If running with Docker port publishing (-p 127.0.0.1:9877:9877), override with:
#   serve -listen 0.0.0.0:9877
CMD ["serve"]
