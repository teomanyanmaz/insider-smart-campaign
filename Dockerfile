FROM node:26-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./

FROM web AS web-build
RUN npm run build

FROM web AS web-test
CMD ["npm", "run", "check"]

FROM golang:1.27 AS go-deps
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

FROM go-deps AS go-build
COPY cmd/ cmd/
COPY evals/ evals/
COPY internal/ internal/
COPY migrations/ migrations/
RUN CGO_ENABLED=0 go build -o /out/ ./cmd/...

FROM go-deps AS go-test
# Builds staticcheck once, so it is cached until go.mod changes.
RUN go tool staticcheck -version
COPY cmd/ cmd/
COPY evals/ evals/
COPY internal/ internal/
COPY migrations/ migrations/
CMD ["sh", "-c", "test -z \"$(gofmt -l .)\" || { gofmt -l .; exit 1; }; go vet ./... && go tool staticcheck ./... && go test -race -count=1 ./..."]

# Without the web app, which the evals don't need.
FROM alpine:3 AS eval
RUN adduser -D app
COPY --from=go-build /out/eval /usr/local/bin/
USER app
CMD ["eval"]

FROM alpine:3 AS app
RUN adduser -D app
COPY --from=go-build /out/ /usr/local/bin/
COPY --from=web-build /web/dist /srv/web
ENV WEB_DIR=/srv/web
USER app
CMD ["api"]
