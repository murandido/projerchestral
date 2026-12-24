FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETARCH VERSION=dev
WORKDIR /src
COPY main.go .
RUN CGO_ENABLED=0 GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /exemplo main.go && mkdir /data

FROM scratch
COPY --from=build /exemplo /exemplo
COPY --from=build --chown=65532:65532 /data /data
USER 65532:65532
EXPOSE 8000
CMD ["/exemplo"]
