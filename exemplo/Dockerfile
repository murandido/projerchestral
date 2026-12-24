FROM scratch
ARG TARGETARCH
COPY dist/exemplo-$TARGETARCH /exemplo
COPY --chown=65532:65532 dist/data /data
USER 65532:65532
EXPOSE 8000
CMD ["/exemplo"]
