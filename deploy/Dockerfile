# Build context is generated from the verified Linux binary, LICENSE, and CA
# bundle only. Never send the repository or host configuration to the builder.
FROM scratch
ARG REVISION
LABEL org.opencontainers.image.source="https://github.com/uichat-mira/cloudpiercer" \
      org.opencontainers.image.revision=$REVISION \
      org.opencontainers.image.licenses="MIT"
COPY cloudpiercer /cloudpiercer
COPY ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY LICENSE /LICENSE
USER 65532:65532
ENTRYPOINT ["/cloudpiercer"]
CMD ["server"]
