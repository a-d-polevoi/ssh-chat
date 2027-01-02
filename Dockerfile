FROM golang:1.26-alpine AS builder

WORKDIR /usr/src/app

COPY . .
RUN apk add make
RUN make build


FROM alpine

RUN apk add --no-cache openssh tzdata
RUN mkdir -p -m 700 /root/.ssh
COPY docker-entrypoint.sh /usr/local/bin/

WORKDIR /usr/local/bin

COPY --from=builder /usr/src/app/ssh-chat .
RUN chmod +x ssh-chat
ENTRYPOINT ["/bin/sh", "/usr/local/bin/docker-entrypoint.sh"]
CMD ["/usr/local/bin/ssh-chat"]
