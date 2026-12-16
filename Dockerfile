FROM golang:1.24-alpine AS build
WORKDIR /app
COPY go.mod *.go ./
RUN go vet ./... && CGO_ENABLED=0 go test ./... && CGO_ENABLED=0 go build -trimpath -o /products .

FROM alpine:3.22
COPY --from=build /products /usr/local/bin/products
USER 65532:65532
EXPOSE 8083
ENTRYPOINT ["/usr/local/bin/products"]
