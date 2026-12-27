# go-update-records

A small Go application, packaged as a Docker container, that keeps DNS records at the hosting provider [Glesys](https://glesys.com) updated with your current IP address. It uses the official [glesys-go](https://github.com/glesys/glesys-go) library.

## Introduction

I am writing this application only to fulfill my own needs, which is to update records on domains with either my public IP or a local IP that starts with a given string. The first version was written in C#, but since Glesys provides a Go library this was the perfect project to try out the Go language. This is my first real Go project.

There are two ways to select the IP address:

- **Public IP:** keeps your domain synced when you host services, in your homelab for example, without a static IP. The address is fetched from [ipify](https://www.ipify.org).
- **Local IP:** uses the first IPv4 address on any network adapter that starts with a given string. Useful if you use your domain name inside a network where the machine gets its address from DHCP.

## How it works

At every interval the application looks up the IP address and updates the configured records that have a different one. If something fails temporarily, it is logged and tried again at the next interval.

- Only existing **A records** (IPv4) are updated. Records are never created or deleted, so create them before you start.
- If a host has several A records, all of them are updated.
- The API key only needs permission for `listrecords` and `updaterecord`.

## Configuration

Configuration is done with environment variables. The application exits with an error message if the configuration is invalid.

| Variable | Required | Default value | Description
| --- | --- | --- | ---
| GLESYS_USERNAME | Yes | | Username (starts with 'cl') for the API
| GLESYS_APIKEY | Yes | | API key for the account
| GLESYS_DOMAINS | Yes | | Domains and hosts to update, see below
| GLESYS_USE_PUBLIC_IP | No | true | `true` to use the public IP, `false` to use a local IP
| GLESYS_IP_STARTS_WITH | If GLESYS_USE_PUBLIC_IP is false | | Start of the local IP to use, for example `192.168.0.`
| GLESYS_TTL | No | 300 | TTL in seconds, set when a record gets a new IP. Use 0 to keep the existing TTL
| GLESYS_INTERVAL | No | 300 | Seconds between runs, must be greater than 0
| GLESYS_VERBOSE | No | false | Enable verbose logging

The format of `GLESYS_DOMAINS` is `<domain1>#<host1>,<host2>|<domain2>#<host1>,<host2>`. Use `@` for the domain itself and `*` for a wildcard record. For example:

```
example.com#@,www,*|example.org#home
```

The defaults come from `config.yml`, which is read from the working directory (`/app` in the container).

## Docker container

An image for amd64 and arm64 is built and published automatically every time code is pushed to master: `ghcr.io/ap-andersson/go-update-records:master`. It runs as a non-root user and does not contain a shell.

Pull requests also publish an image, tagged only with the commit hash, for example `ghcr.io/ap-andersson/go-update-records:sha-1a2b3c4`. Use it to test a change before merging.

Example `docker-compose.yml`:

```yaml
services:
  dns-updater-go:
    image: ghcr.io/ap-andersson/go-update-records:master
    container_name: dns-updater-go
    environment:
      - GLESYS_USERNAME=clxxxx
      - GLESYS_APIKEY=
      - GLESYS_DOMAINS=example.com#@,www,*|example.org#home
      # To use a local IP instead of the public one, uncomment these two and network_mode
      #- GLESYS_USE_PUBLIC_IP=false
      #- GLESYS_IP_STARTS_WITH=192.168.0.
      #- GLESYS_VERBOSE=true
    #network_mode: "host"
    restart: unless-stopped
```

`network_mode: "host"` is only needed for a local IP, since the container otherwise can't see the network adapters of the host.

## Development

Requires Go 1.27 or later.

```
go test ./...
docker build -t go-update-records .
```

To run it without Docker, set the environment variables and run `go run .` in the repository.
