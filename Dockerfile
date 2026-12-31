# Cloud Run image for tinyrag: static Go binary + prebuilt graph index on
# distroless. No shell, no libc, no runtime dependencies.
FROM golang:1.27 AS build
WORKDIR /src
COPY go/go.mod /src/go/go.mod
COPY go /src/go
COPY corpus /src/corpus
COPY eval /src/eval
RUN cd /src/go \
    && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o /out/bootstrap ./cmd/bootstrap \
    && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o /out/tinyrag ./cmd/tinyrag \
    && /out/tinyrag ingest /src/corpus --store /out/store.json >/dev/null \
    && /out/tinyrag build --store /out/store.json --index /out/graph.idx >/dev/null

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/bootstrap /app/bootstrap
COPY --from=build /out/graph.idx /app/data/graph.idx
ENV TINYRAG_INDEX=/app/data/graph.idx
ENV PORT=8080
EXPOSE 8080
ENTRYPOINT ["/app/bootstrap"]
