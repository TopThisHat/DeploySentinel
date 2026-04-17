FROM gcr.io/distroless/static-debian12:nonroot

COPY deploysentinel /usr/local/bin/deploysentinel
COPY deploy/rbac.yaml /usr/local/share/deploysentinel/rbac.yaml

USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/deploysentinel"]
