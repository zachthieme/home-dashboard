FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod ./
COPY main.go CHANGELOG.md ./
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /home-dashboard .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /home-dashboard /home-dashboard
EXPOSE 8080
ENTRYPOINT ["/home-dashboard"]
