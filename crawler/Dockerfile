FROM golang:1.23-alpine AS build

ENV GOTOOLCHAIN=local
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/crawler ./cmd/crawler \
    && CGO_ENABLED=0 go build -o /out/migrate ./cmd/migrate

FROM alpine:3.21

RUN apk add --no-cache ca-certificates
WORKDIR /app
COPY --from=build /out/crawler /crawler
COPY --from=build /out/migrate /migrate
COPY migrations /app/migrations
USER nobody
