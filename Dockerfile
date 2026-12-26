FROM node:26-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./

FROM web AS web-build
RUN npm run build

FROM web AS web-test
CMD ["npm", "run", "check"]

FROM golang:1.27 AS go
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/

FROM go AS go-build
RUN CGO_ENABLED=0 go build -o /out/ ./cmd/...

FROM go AS go-test
CMD ["sh", "-c", "test -z \"$(gofmt -l .)\" || { gofmt -l .; exit 1; }; go vet ./... && go test -race -count=1 ./..."]

FROM alpine:3 AS app
RUN adduser -D app
COPY --from=go-build /out/ /usr/local/bin/
COPY --from=web-build /web/dist /srv/web
ENV WEB_DIR=/srv/web
USER app
CMD ["api"]
