# ssh-chat

Habrachat's fork of [shazow/ssh-chat](https://github.com/shazow/ssh-chat).
Connect over SSH to chat with users on Habrachat and its bridged networks.

## Join Habrachat

```sh
ssh nickname@habra.chat
```

Type `/help` for commands and `/exit` to disconnect.
See the [Code of Conduct](CODE_OF_CONDUCT.md).

## Compiling / Developing

Build this fork with Go 1.26 or later.

```sh
git clone https://github.com/habrachat/ssh-chat.git
cd ssh-chat
make build
```

Use `make run` to start the server on all interfaces on port 2022.

Additionally, `make debug` runs the server with an http `pprof` server. This allows you to open
<http://localhost:6060/debug/pprof/> and view profiling data. See
[net/http/pprof](http://golang.org/pkg/net/http/pprof/) for more information about `pprof`.

## Docker Compose

Compose keeps the server key in the `hostkeys` volume. An empty volume gets a
new key on first start. When upgrading, copy the existing server key from
`/root/.ssh/id_rsa` in the old container into the volume as `id_rsa` (mode 0600)
before starting the new container. Verify the fingerprint before switching over.

## Quick Start

```
Usage:
  ssh-chat [OPTIONS]

Application Options:
  -v, --verbose    Show verbose logging.
      --version    Print version and exit.
  -i, --identity=  Private key to identify server with. (default: ~/.ssh/id_rsa)
      --bind=      Host and port to listen on. (default: 0.0.0.0:2022)
      --admin=     File of public keys who are admins.
      --allowlist= Optional file of public keys who are allowed to connect.
      --whitelist= Alias for --allowlist.
      --require-pubkey
                   Require a public key in addition to any allowlist checks.
                   Has no effect with --unsafe-passphrase.
      --motd=      Optional Message of the Day file.
      --log=       Write chat log to this file.
      --pprof=     Enable pprof http server for profiling.

Help Options:
  -h, --help       Show this help message
```

To try the server locally, create a host key once and start the server.

```sh
ssh-keygen -t ed25519 -N '' -f host_key
./ssh-chat --bind 127.0.0.1:2022 --identity ./host_key --motd ./motd.txt
```

Then run `ssh -p 2022 alice@127.0.0.1` in another terminal.

See [CONTRIBUTING.md](CONTRIBUTING.md) to report bugs or submit changes.

## License

[MIT](LICENSE)
