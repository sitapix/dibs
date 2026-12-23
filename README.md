# dibs

[![CI](https://github.com/sitapix/dibs/actions/workflows/ci.yml/badge.svg)](https://github.com/sitapix/dibs/actions/workflows/ci.yml)
[![Latest release](https://img.shields.io/github/v/release/sitapix/dibs?display_name=tag&sort=semver)](https://github.com/sitapix/dibs/releases/latest)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](https://opensource.org/licenses/MIT)

Check whether a domain name is free across every ICANN TLD, from your terminal.

![dibs demo](demo/demo.gif)

`dibs orbit` checks `orbit` against the 25 most popular TLDs. `dibs --all orbit`
checks all 1400+ ICANN TLDs, and `dibs orbit.dev` checks that one domain. dibs
asks DNS over HTTPS instead of scraping WHOIS, and `--verify` confirms the
results with each registry over RDAP.

dibs is a single binary for macOS and Linux (arm64 and amd64). It depends on
the Go standard library and `golang.org/x/net`.

## Install

### Homebrew

```bash
brew install sitapix/dibs/dibs
```

### Install script

The script downloads the latest release binary, verifies its checksum and
installs it:

```bash
curl -fsSL https://raw.githubusercontent.com/sitapix/dibs/main/install.sh | bash
```

### Go

You need Go 1.26.12 or newer.

```bash
go install github.com/sitapix/dibs@latest
```

To build from a checkout:

```bash
git clone https://github.com/sitapix/dibs.git
cd dibs
make build
```

You can also download a binary from the
[releases page](https://github.com/sitapix/dibs/releases).

## Usage

```bash
dibs orbit                  # the 25 most popular TLDs
dibs --all orbit            # all 1400+ ICANN TLDs
dibs orbit.dev              # one domain
dibs foo.co.uk              # multi-label TLDs work too
dibs --verify orbit         # confirm available names with the registry
dibs --quiet orbit          # print available names only, one per line
dibs                        # prompt for a name
```

An argument with a dot in it is a full domain, and dibs checks that domain
alone. Flags can go before or after the name. `dibs --help` lists them all.

### Choose which TLDs to check

```bash
dibs --tlds com,io,dev,app orbit   # these TLDs
dibs --max-length 3 orbit          # TLDs of 3 characters or fewer
dibs --min-length 4 orbit          # TLDs of 4 characters or more
dibs --limit 50 --all orbit        # stop after 50 TLDs
dibs --sort alpha orbit            # results by TLD, A to Z
dibs --sort length orbit           # results by TLD, shortest first
```

### Output formats

```bash
dibs --json orbit            # JSON, for scripts
dibs --csv orbit             # CSV, for spreadsheets
dibs --no-color orbit        # plain text (dibs also honors NO_COLOR)
```

JSON output looks like this:

```json
{
  "query": "orbit",
  "checked": 25,
  "partial": false,
  "available": [
    { "domain": "orbit.dev", "tld": "dev" }
  ],
  "taken": [
    { "domain": "orbit.com", "tld": "com" }
  ],
  "errors": []
}
```

`--quiet` prints bare names to stdout once every check is done. Lookup errors
go to stderr. With `--verify`, stdout holds only the names a registry confirmed,
and the unverified ones go to stderr too.

### Check a list of names

```bash
dibs --file domains.txt
```

Put one name on each line. A line with a dot in it is a full domain, and dibs
checks that domain alone. Lines that start with `#` are comments.

```text
orbit
atlas
harbor.dev
```

### Speed and retries

```bash
dibs --parallel 200 --all orbit   # parallel queries (default 100, max 500)
dibs --timeout 3 orbit            # seconds to wait per query (default 5)
dibs --retries 3 --all orbit      # retries after a DNS error (default 1)
dibs --refresh --all orbit        # refetch the cached TLD list
```

### Resolvers

dibs queries Quad9 over DoH unless you pick another resolver:

```bash
dibs --provider mullvad orbit   # or nextdns, adguard
dibs --rotate orbit             # spread queries across all four
dibs --doh-url https://dns.example.com/dns-query orbit   # your own DoH server
dibs --no-doh orbit             # system DNS: faster, but plaintext
```

| Provider | Default | Notes                                                                     |
| -------- | ------- | ------------------------------------------------------------------------- |
| Quad9    | Yes     | Non-profit, unfiltered endpoint (`dns10`). [quad9.net](https://quad9.net) |
| Mullvad  |         | [mullvad.net](https://mullvad.net/en/help/dns-over-https-and-dns-over-tls) |
| NextDNS  |         | [nextdns.io](https://nextdns.io)                                          |
| AdGuard  |         | Unfiltered endpoint. [adguard-dns.io](https://adguard-dns.io)             |

None of the built-in providers is a domain registrar, and all four use
unfiltered endpoints so that a blocklist can't hide a registered domain. For
any other resolver, Cloudflare or Google included, pass its URL to `--doh-url`.

## Configuration

Set your defaults in `~/.config/dibs/config`:

```ini
# max concurrent DNS queries (default: 100, max: 500)
parallel=100

# DNS query timeout in seconds (default: 5)
timeout=5

# retry count on error (default: 1)
retries=1

# DoH provider: quad9, mullvad, nextdns, adguard (default: quad9)
provider=quad9
```

dibs supports these four keys and exits with an error on any other.
Command-line flags override the file.

## How it works

### DNS scan

1. dibs fetches the official TLD list from
   [IANA](https://data.iana.org/TLD/tlds-alpha-by-domain.txt) and caches it
   for 24 hours in `~/.cache/dibs/tlds.txt`.
2. It runs parallel A-record lookups over DoH, or NS lookups over system DNS
   with `--no-doh`.
3. NXDOMAIN means available. NOERROR means taken.

Two cases break that rule, and dibs handles both.

A filtering resolver answers NXDOMAIN for names on its blocklist, even though
someone has registered them. An NXDOMAIN that comes from the registry carries
an SOA record ([RFC 2308](https://datatracker.ietf.org/doc/html/rfc2308)), and
one that a blocklist made up usually doesn't. dibs reports an NXDOMAIN without
an SOA record as an error instead of "available".

A few TLDs (`.ws`, for example) answer every name, so every name under them
looks taken. The first time a TLD says "taken", dibs looks up a random name
under it. If that name resolves too, the TLD is a wildcard, and a name counts
as taken only when its answer differs from the wildcard's. The check costs at
most one extra query per TLD.

DNS can't see a domain that someone registered without setting up nameservers.
That domain looks available. Run `--verify` to catch it.

### DoH privacy

dibs sends queries in
[RFC 8484](https://datatracker.ietf.org/doc/html/rfc8484) wire format and pads
each one to a 128-byte block
([RFC 7830](https://datatracker.ietf.org/doc/rfc7830),
[RFC 8467](https://datatracker.ietf.org/doc/rfc8467)). Someone watching the
connection can't tell queries apart by ciphertext size. dibs also suppresses
the `User-Agent` header.

### Single-domain mode

When the argument contains a dot (`bas.il`, `foo.co.uk`), dibs skips the TLD
sweep. It splits the input with the
[Public Suffix List](https://publicsuffix.org/), which
`golang.org/x/net/publicsuffix` compiles into the binary, so `.co.uk` and
`.com.br` each parse as one TLD.

dibs rejects input that nobody can register: subdomains (for
`mail.google.com`, check `google.com`), made-up TLDs like `.tld`, and PSL
private suffixes like `.github.io`. The DNS and RDAP checks work the same way
as in a sweep. You can't combine a full domain with `--all`, `--tlds`,
`--limit`, `--sort`, `--min-length` or `--max-length`.

### RDAP verification

With `--verify`, dibs checks again the domains that DNS couldn't settle: the
ones it reported as available, and the ones whose lookup ended in an error (a
registered domain with broken nameservers, for example).

1. dibs fetches the [IANA RDAP bootstrap](https://data.iana.org/rdap/dns.json)
   file and caches it for 24 hours.
2. It asks the TLD's registry about each domain over HTTPS
   ([RFC 7480](https://datatracker.ietf.org/doc/html/rfc7480)).
3. HTTP 200 means the registry has the domain, so dibs marks it taken. HTTP
   404 means it doesn't, so dibs marks it available.

dibs finds each registry's RDAP server in the bootstrap file and queries that
server itself, with no redirect service in between. Every gTLD supports RDAP.
Some ccTLDs don't, and their results stay unverified.

Registries also limit how many RDAP queries they accept. dibs sends each server
at most four queries at a time and retries a refused one twice. If the server
still refuses, dibs stops asking it for the rest of the run. dibs marks each
available domain it couldn't confirm as "unverified" and gives the reason. If
the registry refused the query, try again later. JSON output lists these
domains in `verify.unverified_domains`, and CSV output reports them on stderr.

## Limits

> [!IMPORTANT]
> dibs tells you what is probably available. The registrar has the final say.

A domain can pass the DNS and RDAP checks and still not be for sale.
Registries hold names back for premium pricing, trademark protection (TMCH) or
other policy reasons without creating DNS records or RDAP entries for them.
When you try to buy one of these names, the registrar rejects the order or
quotes a higher price.

Some ccTLDs, `.il` and `.ve` among them, sell second-level names to local
residents or registered entities and to nobody else, even when DNS and RDAP
both show the name as available.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
