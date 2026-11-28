FROM golang:1.25.9-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /order-manager ./cmd/order-manager

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /order-manager /order-manager
# /etc/kdraigo-om holds manager.yaml, orders.yaml and the two key files;
# /var/lib/kdraigo-om keeps the journal and the session. Mount both.
VOLUME ["/var/lib/kdraigo-om"]
ENTRYPOINT ["/order-manager", "--config", "/etc/kdraigo-om/manager.yaml"]
