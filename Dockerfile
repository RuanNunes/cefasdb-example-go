FROM golang:1.24-alpine AS build
WORKDIR /app
COPY go.mod main.go ./
RUN CGO_ENABLED=0 go build -trimpath -o /audit .

FROM alpine:3.22
WORKDIR /app
COPY --from=build /audit /app/audit
USER 65532:65532
ENTRYPOINT ["/app/audit"]
