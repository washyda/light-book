FROM docker.io/library/node:24-bookworm-slim AS frontend
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci --prefer-offline --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM docker.io/library/golang:1.26-alpine AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY main.go ingress.go ./
COPY internal/ ./internal/
COPY web/*.go ./web/
COPY --from=frontend /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -buildvcs=false -tags embedweb -trimpath -o /out/lightbook .
RUN mkdir -m 0755 /out/data && mkdir -m 1777 /out/tmp

FROM scratch
COPY --from=backend /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=backend /out/lightbook /usr/local/bin/lightbook
COPY --from=backend --chown=10001:10001 /out/data /data
COPY --from=backend --chmod=1777 /out/tmp /tmp
USER 10001:10001
ENV LIGHTBOOK_DB_FILE=/data/lightbook.db
VOLUME ["/data"]
EXPOSE 28823
ENTRYPOINT ["/usr/local/bin/lightbook"]
