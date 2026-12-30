# Comparison with zappaz-lite

`tools/bench` measures zappaz-go and zappaz-lite on the same machine, for issue [#14](https://github.com/benalexb/zappaz-go/issues/14). It never connects to WhatsApp: both apps get the same synthetic messages, and they run on a Docker network without internet.

**There are no results yet.** They need a machine that runs nothing else. The numbers of a shared cloud machine only show that the tool works, so they do not belong here.

## Run it

You need Linux, Docker, Go, Bun, and zappaz-lite in the folder next to this repository, at the commit in §2.1 of the [plan](../IMPLEMENTATION_PLAN.md).

```bash
make bench-build    # both production images, and the zappaz-go program that replays messages

# Image size, start time and idle memory: about 25 minutes
bun tools/bench/run.ts footprint --app-cpus 0-1 --db-cpus 2-3 --out docs/benchmarks/results/footprint.json

# Memory for each session: about 2.5 hours
bun tools/bench/run.ts replay --sessions 1,10,50,100,250,500 --rate 0.2 --messages 24 --warmup 10 \
  --app-cpus 0-1 --db-cpus 2-3 --out docs/benchmarks/results/sessions.json

# Highest speed of one session
bun tools/bench/run.ts replay --sessions 1 --rate 0 --messages 20000 --warmup 5000 \
  --app-cpus 0-1 --db-cpus 2-3 --out docs/benchmarks/results/speed.json

# Delay at fixed rates
bun tools/bench/run.ts replay --sessions 1 --rate 25,50,100 --messages 3000 --warmup 5000 \
  --app-cpus 0-1 --db-cpus 2-3 --out docs/benchmarks/results/delay.json
```

Each command prints a table, and `--out` also saves every single run with the machine, the versions and the options. Leave at least one CPU for the tool itself. The containers, the network and the databases are removed at the end.

## What is measured

- **`footprint`** starts the unchanged images, with an administrator and without sessions. The first start of each is not counted. zappaz-lite has a second column without its migration step, because its image migrates in a process of its own before the server, and zappaz-go does it inside the server. The start time runs from the start of the container's process until `/health` answers.
- **`replay`** starts the real server of each app with N sessions whose WhatsApp client is a stand-in. Each session then gets the same messages, one at a time, through the listener that the app gives its WhatsApp library.
- **Rate.** With `--rate`, a message is due at a fixed time, also when the one before it was slow, and p50 and p99 count from that time. With rate 0 the next message follows at once, and the time is that of the handler alone. A row marked "overloaded" did not keep up. Its delay only shows how long the run was, and the memory for each session leaves it out.
- **Memory** is the PSS of all processes in the container, before the first message and after the last one. The peak is the highest RSS since the start.
- **Order.** The apps take turns, and the one that starts changes every round. Every run gets a new database.
- **Same work.** After each run the tool compares what the two apps stored: chat, sender, type, text, time and media fields of every message. It stops when a message is missing or different.

## Limits

- **WhatsApp itself is left out:** the connection, the encryption, and the store for the keys. The real memory for each session is higher in both apps. In a trial, the part that this tool sees was well under 1 MiB for each session, so most of it can be in what is left out.
- **The mix of messages is an assumption:** 70% text, 10% replies, 5% links, 15% media, contacts and locations, with 30% in groups. It becomes a measured one when the message types of a test account have been counted.
- **Not covered yet:** reactions, edits, deleted messages, receipts, history imports, HTTP requests, open browsers, webhooks and a run of 24 hours.
- **Known differences:** zappaz-go uses up to 20 database connections and zappaz-lite 10. PostgreSQL has its default settings, except `max_connections`.
- **Both replay programs do the same by hand.** `tools/bench/replay/main.go` and `tools/bench/replay-lite.ts` have to change together.
- **CI only builds and unit-tests the tool.** Nobody notices there when a new version of zappaz-lite breaks `replay-lite.ts`.
