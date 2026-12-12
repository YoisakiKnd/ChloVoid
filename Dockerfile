FROM golang:1.26-alpine AS build
WORKDIR /src
COPY server-go/go.mod server-go/go.sum ./
RUN go mod download
COPY server-go/ ./
RUN mkdir -p /out/data/state /out/data/vault && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/chlovoid-server ./cmd/server && \
    chown -R 65532:65532 /out/data

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/ /
USER 65532:65532
ENV TMPDIR=/data/state
VOLUME ["/data"]
EXPOSE 8080
HEALTHCHECK --interval=20s --timeout=5s --start-period=45s --retries=3 CMD ["/chlovoid-server","-check"]
ENTRYPOINT ["/chlovoid-server"]
CMD ["-listen","0.0.0.0:8080","-vault","/data/vault","-state","/data/state"]
