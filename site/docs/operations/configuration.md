---
title: Configuration
description: Every environment variable the Trail server reads, plus allowed origins, trusted proxies and Cloudflare, AI agent lists, the ingest rate limit, environments and the trail commands.
---

# Configuration

Trail reads its settings from the environment at startup. Nothing is stored in a config file. Sites are the exception: they live in the database and you manage them in **Settings** in the dashboard.

| Variable | Default | What it does |
|---|---|---|
| `TRAIL_PASSWORD` | generated | Password for the dashboard. Use 12 characters or more: a shorter one works, but the log warns at every start. When unset, Trail generates one on the first start of a new database, prints it once in the log (`Log in with: ...`) and stores only its SHA-256. `trail reset-password` makes a new one. A set `TRAIL_PASSWORD` always wins |
| `TRAIL_SITES` | empty | Optional comma list of `id=domain`, e.g. `blog=example.com,docs=docs.example.com`. Each entry is added at startup if the database lacks it; sites you edited in the dashboard keep their edits. A new site needs a domain with a dot (or `localhost`) and an id other than `all`; an entry without that is left out, and the log says so. You can add sites in Settings instead. Events for ids that are not registered are rejected. The domain decides the environment tag (below) |
| `TRAIL_DB` | `trail.db` (`/data/trail.db` in the Docker image) | Path of the SQLite file |
| `TRAIL_ADDR` | `:8080` | Listen address. Use `127.0.0.1:8080` behind a local proxy |
| `TRAIL_TZ` | `UTC` | IANA timezone for daily buckets and the private-mode key rotation. The dashboard shows days in this zone. install.sh writes the server's own zone. A name Trail does not know stops the server at start |
| `TRAIL_SECRET` | stored in the database | Signs dashboard session cookies. At least 32 characters. When unset, a random key is created on first start and kept in the database, so logins survive restarts with no setup. Set it only to share one key between databases or to rotate it |
| `TRAIL_GEO_DB` | unset | Path to your own City `.mmdb`, such as GeoLite2 City, for region and city. Without it, the built-in database gives country only. See [Geo database](/operations/geo) |
| `TRAIL_API_TOKENS` | unset | Comma list of `name:token:scope` for the [read API and MCP](/api/tokens). Scope is `read` or `write`; tokens shorter than 24 characters stop the server at startup |
| `TRAIL_INGEST_RPS` | `50` | Requests per second per client IP on `/_t/e`, with a burst of twice that. Over the limit is `429`. `0` turns the limit off. See [Rate limit](#rate-limit) |
| `TRAIL_TRUSTED_PROXIES` | `private,cloudflare` | Which proxies may tell Trail the visitor IP. See [Client IP and proxies](#client-ip) |
| `TRAIL_AGENT_LISTS` | unset | `off` stops Trail fetching the published AI agent IP lists and signature keys, so agents are recognised by user agent only. Any other value stops the server at startup. See [AI agent lists](#ai-agent-lists) |
| `TRAIL_DEMO` | unset | `1` serves a read-only demo with generated data at `/demo` |

## Allowed origins

The ingest endpoint `/_t/e` accepts events for a site only from a browser page on an allowed host. Trail reads the `Origin` header, or the host of the `Referer` when there is no `Origin`, and allows:

- the site's domain and any subdomain of it: `example.com` and `www.example.com`, but not `evil-example.com`;
- each entry in the site's allowed origins: an exact host such as `staging.example.org`, `*.example.org` for every subdomain, or a suffix pattern for preview deployments (below). A site can have up to 20;
- `localhost`, `127.0.0.1` and `[::1]`, so local development works.

Preview deployments get a new host per branch or commit, so allow them with a pattern:

| Host | Pattern |
|---|---|
| Vercel previews (`myapp-git-fix-acme.vercel.app`) | `*-acme.vercel.app`, where `acme` is your team's slug |
| Netlify deploy previews (`deploy-preview-12--mysite.netlify.app`) | `*--mysite.netlify.app` |

A `*-` pattern must end in a host of at least three labels, so it can never cover a whole registrable domain. The Install panel suggests the Vercel pattern when it sees a refused `*.vercel.app` host.

Anything else gets an empty `403`. A request with neither `Origin` nor `Referer` is refused too, so a bare `curl` needs an `Origin` header to get through. The tracker does not retry a `403`; it drops the events.

Each refused event is counted per site. The Settings live check shows the count with a warning, and `GET /api/v1/sites/{id}/status` returns it as `rejected24h`. The count lives in memory, covers about the last 24 hours, and resets on restart.

A `/_t/*` rewrite on your own domain keeps working, because the browser sends your domain as the `Origin`. Edit a site's list in **Settings**, under the `...` menu, **Allowed origins**, or with `PATCH /api/v1/sites/{id}` (see the [Read API](/api/read-api#sites)).

## Client IP and proxies {#client-ip}

Trail uses the visitor IP for the rate limit, the country lookup and the private-mode visitor key. It never stores the IP.

`X-Forwarded-For` and `CF-Connecting-IP` are plain request headers, so anyone can send them. Trail believes them only when the connection comes from a proxy you trust, set with `TRAIL_TRUSTED_PROXIES`:

| Value | Trusted peers |
|---|---|
| unset | Same as `private,cloudflare` |
| `private` | Loopback and private ranges: `127.0.0.0/8`, `::1`, `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7` |
| `cloudflare` | Cloudflare's published ranges, bundled in the binary |
| an IP or CIDR | That address or range, such as `203.0.113.10` or `2001:db8::/32` |
| `none` | Nobody. The connection's own address is always the client |

Combine entries with commas, e.g. `private,198.51.100.0/24`. A list replaces the default, so add `private` or `cloudflare` back if you still need them. A bad entry stops the server at startup.

How Trail picks the IP:

1. Start at the connection's address. If it is not trusted, that is the client, whatever the headers say.
2. If it is trusted, step to the rightmost `X-Forwarded-For` entry, the one that proxy added. Keep stepping left past trusted addresses. The first untrusted one is the client. Trail never takes the leftmost entry on trust, since the visitor can put anything there.
3. If the hop that delivered the request is a Cloudflare address (and `cloudflare` is trusted), Trail uses `CF-Connecting-IP`, which Cloudflare always overwrites.

Entries may carry a port (`203.0.113.5:443`, `[2001:db8::5]:443`). An entry that is not an IP stops the walk at the last good hop. `X-Real-IP` is ignored.

Common setups:

- **nginx or Caddy on the same machine or LAN.** Works with the default. Caddy sets `X-Forwarded-For` for you; in nginx use `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;`. Bind Trail to `127.0.0.1:8080` so nobody reaches it around the proxy.
- **Cloudflare in front of Trail.** Works with the default, directly or through a local nginx or Caddy. Trail uses `CF-Connecting-IP` only when the request reached it from a Cloudflare address.
- **Docker.** The proxy reaches the container from a private bridge address, so the default works. A port published straight to the internet is not trusted, so a visitor's own header is ignored.
- **Fly.io.** Works with the default. Fly's proxy connects from a private address and adds the app's own address at the end of `X-Forwarded-For`. When Trail runs on Fly (`FLY_APP_NAME` is set there), it skips that address and takes the client that Fly reports in `Fly-Client-IP`. With Cloudflare in front of Fly, `CF-Connecting-IP` is used as usual. Outside Fly, `Fly-Client-IP` is ignored.
- **A load balancer with a public address.** Add its IP or range, e.g. `TRAIL_TRUSTED_PROXIES=private,198.51.100.0/24`.
- **A `/_t/*` rewrite on Vercel or Netlify.** Their requests come from public addresses that change, so Trail sees their edge IP, not the visitor's: countries are wrong and visitors share one rate-limit bucket. If you accept that anyone could then send a forged header, trust every peer with `TRAIL_TRUSTED_PROXIES=0.0.0.0/0,::/0`. See [Rewrites](/install/rewrites#forward-the-visitor-ip).

A visitor on a trusted private network can still write their own `X-Forwarded-For`, since their address is trusted. If that matters, list only your proxy's address instead of `private`.

## Cloudflare {#cloudflare}

Trail trusts Cloudflare's headers only when the request reached it from an address in Cloudflare's published ranges, and only while `cloudflare` is in `TRAIL_TRUSTED_PROXIES` (it is by default). From anywhere else, these headers are ignored, however they are spelled:

| Header | Used for |
|---|---|
| `CF-Connecting-IP` | The visitor IP |
| `CF-IPCountry` | The country. `XX` (unknown) and `T1` (Tor) are ignored |
| `CF-Region-Code`, `CF-IPCity` | Region and city. Cloudflare sends them when its visitor location headers are turned on |

A field Cloudflare leaves empty falls back to the [geo database](/operations/geo). A missing or invalid country drops the region and city too. Private-mode visitors keep the country only.

The ranges are bundled in the binary, not fetched. They change rarely. Each release bundles the current list; to refresh it in a source build, run `make cloudflare-ips` and rebuild.

## AI agent lists

To mark an AI agent as Verified (see [AI visibility](/dashboard/ai-visibility#verified-and-claimed)), Trail downloads the agent operators' published IP lists and Web Bot Auth key directories. It keeps them in memory, refreshes them about every 24 hours (Anthropic's list about every hour, because it says it is valid for that long, and the keys every 6 hours), and retries 15 minutes after a failure. A request signed with a key Trail does not know makes it fetch the keys again, at most once a minute. Ingest never waits for a download: a request is classified with whatever is cached at that moment.

Trail fetches only these fixed URLs, over HTTPS, with a 10 second timeout, a 2 MiB body limit and at most 3 redirects on the same host. It never fetches a URL taken from a request.

An address in an agent's list makes its visitor an agent, so Trail is careful with what it downloads:

- a file with a range wider than `/12` (IPv4) or `/28` (IPv6) is refused, and the last good copy stays in use;
- a file that lost more than half of its entries is taken only when the next download says the same;
- a copy that could not be refreshed for 7 days is no longer used. Agents are then recognised by user agent only.

The log has one line when a list starts to fail, such as `agents: list google-agents: 404 Not Found; ...`, and one when it works again.

| List | URL |
|---|---|
| Anthropic agents | `https://claude.com/.well-known/sail` |
| Google agents | `https://developers.google.com/static/crawling/ipranges/user-triggered-agents.json` |
| OpenAI crawlers | `https://openai.com/gptbot.json`, `https://openai.com/searchbot.json`, `https://openai.com/chatgpt-user.json`, `https://openai.com/adsbot.json` |
| Perplexity crawlers | `https://www.perplexity.ai/perplexitybot.json`, `https://www.perplexity.ai/perplexity-user.json` |
| OpenAI signature keys | `https://chatgpt.com/.well-known/http-message-signatures-directory` |
| Google signature keys | `https://agent.bot.goog/.well-known/http-message-signatures-directory` |

So the outbound hosts are `claude.com`, `developers.google.com`, `openai.com`, `www.perplexity.ai`, `chatgpt.com` and `agent.bot.goog`. Allow these on your firewall, or turn the downloads off:

```sh
TRAIL_AGENT_LISTS=off
```

With the lists off, agents are still recognised, but by user agent only, and the dashboard shows them as Claimed. The AI visibility method note says "Lists unavailable". Crawler requests are no longer checked against the crawler IP lists either. The log says `agents: TRAIL_AGENT_LISTS=off` at startup.

## Rate limit

`/_t/e` is open to the internet, so Trail limits each client IP to `TRAIL_INGEST_RPS` requests per second (default 50), with a burst of twice that. A request over the limit gets `429` with `Retry-After: 1`. The tracker sends a refused pageview again with backoff (after 1, 2, 4 seconds and so on, up to about 8 minutes, for as long as the page is open), and a refused batch of other events too when it was sent because the tab was hidden. A batch sent while the visitor leaves the page goes out with `sendBeacon`, whose answer the page cannot read, so that one is sent again only in full mode, by the next page, when it holds more than the time on one page. See [Delivery health](/dashboard/delivery) for what happens when the server was already failing. Set `0` to turn the limit off.

- The client IP comes from [Client IP and proxies](#client-ip): forwarding headers count only from a trusted proxy, so a client cannot dodge its bucket by sending a new `X-Forwarded-For` each time. Behind a proxy, make sure it forwards the visitor's address and is trusted. If not, every visitor looks like one IP and shares one bucket.
- Trail keeps one bucket per IP, keyed by a hash under a random per-process key, so it never holds a raw IP. An IPv6 visitor is keyed by its /64 network, because one device can use any address in it; all of a household's addresses share one bucket. It tracks up to 100,000 IPs at once and forgets buckets that have refilled.
- When the table is full of busy clients, any new IP shares one overflow bucket with 20 times the rate of a single IP. A flood of fresh addresses stays capped instead of getting through unlimited.

The default suits most sites: one visitor sends a few requests per page. Raise it only if a shared office or proxy address sends more than 50 requests a second.

## Size limits

A request to `/_t/e` may be up to 64 KB and hold up to 50 events. Each event stores at most:

| Field | Limit | A longer value is |
|---|---|---|
| Page path, route, referrer | 2,048 bytes each | shortened. UTM tags and the referrer's site are still read from the whole URL |
| Event name | 800 bytes | shortened |
| UTM tags | 256 bytes each | shortened |
| `data-env` | 64 bytes | shortened |
| A text property | 1,024 bytes | shortened |
| A property name, or a number | 128 or 1,024 bytes | refused: the event is skipped |
| All properties together | 8 KB as stored | shortened: the longest texts are cut to one common length until all fit. Numbers and texts up to 64 bytes stay whole, so a purchase keeps its amount and currency. The event is skipped only if that is still too much |
| User id | 256 bytes | not stored: `identify` is skipped, other events are kept without it |

Shortening never cuts a character in half. A skipped event is counted in `X-Trail-Rejected`. Values that an older version stored stay as they are.

## Login lock

Wrong dashboard passwords are counted per client address over 15 minutes:

| Address | Wrong passwords that lock it |
|---|---|
| An IPv4 address, or an IPv6 /64 network | 5 |
| An IPv6 /60 network | 10 |
| An IPv6 /56 network | 20 |
| An IPv6 /52 network | 40 |
| An IPv6 /48 network | 80 |

While an address is locked, every login from it gets `429` with `Retry-After`, even with the right password. The wider IPv6 networks are there because a provider gives one customer many /64s. Each allows twice as many as the one inside it, so one customer with a /60, /56 or /52 cannot lock out the neighbours; several together can. Logins from other addresses are not affected, and neither are people who are already signed in, API tokens, share links and event collection. The log names the address: `auth: login locked for ...`.

People behind one shared address share the count: an office, a VPN, or a proxy that Trail does not trust. If the log shows your proxy's address instead of a visitor's, set [`TRAIL_TRUSTED_PROXIES`](#client-ip), or any visitor can lock you out. The counts live in memory, so restarting Trail clears a lock.

The lock limits guessing, but someone with many addresses still gets a few guesses from each. Use a long password, or keep the generated one.

## Environments

Every event carries an environment. If the script sets `data-env`, that value is used. Otherwise the server derives it from the page's host:

| Page host | Environment |
|---|---|
| `localhost`, `*.localhost`, `*.local`, a private or loopback IP | `development` |
| The domain of the site (a leading `www.` is ignored) | `production` |
| A subdomain of the site's domain, such as `app.example.com` | `production`, unless a label in front of the domain looks like staging |
| Anything else, such as a preview deployment URL | `preview` |

The staging labels are `staging`, `stage`, `preview`, `dev`, `test`, `qa`, `uat` and `sandbox`, and any label starting with `pr-`, `preview-` or `staging-`. So `staging.example.com` and `pr-42.app.example.com` are `preview`, while `app.example.com` and `eu.example.com` are `production`. If the site's domain is empty, everything that is not local is `preview`. Set `data-env` on the tag to override any of it.

The dashboard and the API show `production` unless you choose another environment: in the dashboard, in the line under the header; in the API, with `env`.

## Commands

```sh
trail            # same as trail serve
trail serve      # run the server
trail seed       # fill TRAIL_DB with ~30 days of generated data, for trying the dashboard
trail crawlers import --site ID [--format combined|caddy] [--since auto|RFC3339] [--url URL --token T] FILE|-
                 # import AI crawler requests from an access log, see AI crawlers
trail health     # exit 0 if the server on TRAIL_ADDR is healthy (/healthz, the Docker health check)
trail reset-password  # replace the generated dashboard password in TRAIL_DB and print it; restart afterwards
trail compact    # shrink the TRAIL_DB file and clear what deleted rows left in it; see Upgrades
trail unfold     # before going back to a version older than v0.2.0; stop the server first, see Upgrades
trail demo record --out DIR --plan FILE  # record the static demo (for work on Trail itself)
trail version    # print the version
trail help       # list the commands
```

In Docker, run them with `docker exec trail /trail <command>`. With the install script, `TRAIL_DB` is set for the service only, so name it: `sudo -u trail env TRAIL_DB=/var/lib/trail/trail.db trail <command>`. [Upgrades](/operations/upgrades) says when `compact` and `unfold` are needed.

Run one server per database. A second one on the same file works, but counts private visitors a second time and has its own rate limits, so Trail warns about it in the log. The empty `.lock` file next to the database is how it notices.

### Health check {#health}

`GET /healthz` answers `200 ok` without a login. It answers `503` when the database does not respond, or when no event could be written for a minute or more, for example on a full disk. A short lock, such as a backup, does not turn it red. Point uptime monitors at it.

While events cannot be written, Trail keeps up to 20,000 of them in memory, retries every 30 seconds or sooner, and logs `store: flush failed`. When that is full it answers `503` to the tracker, which sends its events again later. So fix the cause (free some disk space) before you restart: a restart drops what waits in memory if the database still cannot be written. For the same reason, do not let a tool restart Trail on the first red check. Docker alone only reports `unhealthy` and restarts nothing.

`trail seed` uses the ids in `TRAIL_SITES`, or `demo` and `docs` when it is empty. It writes events only, so add the same ids in Settings (or `TRAIL_SITES`) to see them in the dashboard. Do not run it against a production database.

### When an event is on disk {#durability}

Trail answers an event with `204` once it is accepted, and writes the accepted events to the database together: once a second, or as soon as 500 wait. A clean stop writes what is left. A crash, a `kill -9` or the kernel's out-of-memory killer loses what came in since the last write. That is a second of traffic at most, or everything that waits when the database cannot be written (see [Health check](#health)). After a power cut or a crash of the whole machine, events that the operating system had not written yet can be missing too. The database itself stays intact in every case.

Writing more often would not change much. Four writes a second bring the window down to a quarter of a second, but put about half as much again on the disk for the same events, and every write briefly stops the others. If you must not lose a single event, such as a payment, record it in your own system as well.

## Next

- Run Trail under [Docker](/install/docker) or a [binary with systemd](/install/binary).
- Create [API tokens](/api/tokens).
- Capture [AI crawlers](/add/ai-crawlers).
- Keep the data safe with [Backups](/operations/backups).
