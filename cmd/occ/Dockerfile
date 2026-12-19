# Use Alpine for minimal image with shell support
FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf

ARG TARGETOS
ARG TARGETARCH

LABEL org.opencontainers.image.source="https://github.com/openriti-platform/openriti"
LABEL org.opencontainers.image.description="OpenRiti CLI"
LABEL org.opencontainers.image.license="Apache-2.0"

# Copy the pre-built binary produced by the Makefile into the image
COPY bin/dist/${TARGETOS}/${TARGETARCH}/occ /usr/local/bin/occ

# Create home directory for nobody user with proper permissions
RUN mkdir -p /home/nobody && chown -R nobody:nobody /home/nobody

# Set HOME environment variable
ENV HOME=/home/nobody

# Use non-root user for security (nobody user in Alpine)
USER nobody:nobody

# Set working directory in the container
WORKDIR /home/nobody

# Entrypoint: run the binary
ENTRYPOINT ["occ"]
