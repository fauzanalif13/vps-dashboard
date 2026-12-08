# vpsdash-sync: keeps ~/vps-dashboard and GitHub in step, and redeploys the
# dashboard when its code changes. See sync.sh.
FROM alpine:3.22
ARG UID=1000
ARG GID=1000
RUN apk add --no-cache bash git openssh-client inotify-tools docker-cli docker-cli-compose docker-cli-buildx \
 && addgroup -g "$GID" vdsync && adduser -D -u "$UID" -G vdsync -h /tmp/home vdsync
COPY sync.sh /usr/local/bin/vpsdash-sync
USER vdsync
ENTRYPOINT ["/usr/local/bin/vpsdash-sync"]
