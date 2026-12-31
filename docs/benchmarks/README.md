# Comparison with zappaz-lite

`tools/bench` measures zappaz-go and zappaz-lite on the same machine, for issue [#14](https://github.com/benalexb/zappaz-go/issues/14). It never connects to WhatsApp: both apps get the same synthetic messages, and they run on a Docker network without internet.

## Results

Measured on 2026-12-31 with zappaz-go `4a899d4` and zappaz-lite `3eaffca`, on an AMD Ryzen 9 9950X with 60 GiB of memory, Fedora 45 and PostgreSQL 17. The app had two cores and the database two others. Each value is the median of 5 rounds, or of 20 for the start, with the lowest and the highest in parentheses. Every single run is in [`results/`](results/).

| | zappaz-go | zappaz-lite |
| --- | --- | --- |
| Compressed image | 85.1 MB | 598.2 MB |
| Start until `/health` answers | 0.089 s (0.081 to 0.092) | 0.980 s (0.962 to 0.997) |
| The same without the migration step | | 0.489 s (0.472 to 0.497) |
| Memory after 10 minutes idle, one run | 35.3 MiB | 189.9 MiB |
| CPU in these 10 minutes, one run | 0.03 s | 0.27 s |
| Memory with 500 simulated sessions, after the messages | 58.6 MiB (58.1 to 59.8) | 273.1 MiB (264.0 to 280.8) |
| Peak memory of that run | 81.3 MiB (80.0 to 81.7) | 480.8 MiB (476.6 to 488.6) |
| Highest speed of one session | 1002 messages/s (550 to 1011) | 400 messages/s (397 to 403) |
| Median delay at 100 messages/s | 1.7 ms (1.7 to 2.1) | 2.6 ms (2.6 to 2.7) |
| p99 delay at 100 messages/s | 2.5 ms (2.3 to 3.1) | 10.0 ms (9.9 to 10.1) |
| CPU of the app for each message at 100 messages/s | 0.13 ms (0.13 to 0.14) | 1.43 ms (1.43 to 1.44) |

**Memory for each session.** Before the first message, each added session takes about 22 KiB in zappaz-go and 53 KiB in zappaz-lite. After the messages it is 99 KiB in zappaz-lite. For zappaz-go there is no usable value (-4 KiB): its memory falls between 10 and 50 sessions, probably because garbage is freed. So in both apps nearly all of the measured memory is that of the server itself, and these numbers do not say how many real sessions fit on a server. The connection to WhatsApp is not in them.

**What is not explained.**

- At 25 messages/s, both apps had pauses of up to 1.8 seconds in some rounds. The p99 delay there was between 3.3 and 523.5 ms in zappaz-go, and between 12.2 and 959.6 ms in zappaz-lite, so it compares nothing.
- One of the five speed runs of zappaz-go reached only 550 messages/s, and the other four at least 914. The database used about three times the CPU in that run.
- The system log of the machine shows no backup, indexing or disk error at those times.

## Run it

You need Linux or a Mac, Docker, Go, Bun, and zappaz-lite in the folder next to this repository, at the commit in §2.1 of the [plan](../IMPLEMENTATION_PLAN.md).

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

Each command prints a table, and `--out` also saves every single run with the machine, the versions and the options. The CPU numbers are an example for 6 CPUs or more: leave at least one for the tool itself. On a Mac, Docker runs in a virtual machine. Give it at least 6 CPUs and 8 GB, close other programs, and keep the Mac awake and plugged in (`caffeinate -i` before the command). The containers, the network and the databases are removed at the end.

## What is measured

- **`footprint`** starts the unchanged images, with an administrator and without sessions. The first start of each is not counted. zappaz-lite has a second column without its migration step, because its image migrates in a process of its own before the server, and zappaz-go does it inside the server. The start time runs from the start of the container's process until `/health` answers.
- **`replay`** starts the real server of each app with N sessions whose WhatsApp client is a stand-in. Each session then gets the same messages, one at a time, through the listener that the app gives its WhatsApp library.
- **Rate.** With `--rate`, a message is due at a fixed time, also when the one before it was slow, and the delay counts from that time. The timers of Go and Bun wake up to about 1 ms late, which is part of the delay but not of the handler time. With rate 0 the next message follows at once, and the time is that of the handler alone. A row marked "overloaded" did not keep up in at least one run. Its delay only shows how long the run was, and the memory for each session leaves it out.
- **Memory** is the PSS of all processes in the container, before the first message and after the last one. The peak is the highest RSS since the start. The memory after the messages includes garbage that the runtime has not freed yet, so the memory for each session needs many sessions and several rounds.
- **CPU** is that of the whole container. Health checks of Docker are off, because only the image of zappaz-go has one.
- **Order.** The apps take turns, and the one that starts changes every round. Every run gets a new database.
- **Same work.** After each run the tool compares what the two apps stored: chat, sender, type, text, time and media fields of every message. It stops when a message is missing or different.

## Limits

- **WhatsApp itself is left out:** the connection, the encryption, and the store for the keys. The real memory for each session is higher in both apps. In a trial, the part that this tool sees was well under 1 MiB for each session, so most of it can be in what is left out.
- **The mix of messages is an assumption:** 70% text, 10% replies, 5% links, 15% media, contacts and locations, with 30% in groups. It becomes a measured one when the message types of a test account have been counted.
- **Not covered yet:** reactions, edits, deleted messages, receipts, history imports, HTTP requests, open browsers, webhooks and a run of 24 hours.
- **Known differences:** zappaz-go uses up to 20 database connections and zappaz-lite 10. PostgreSQL has its default settings, except `max_connections` and the extension `pg_stat_statements`, which counts the statements.
- **Both replay programs do the same by hand.** `tools/bench/replay/main.go` and `tools/bench/replay-lite.ts` have to change together.
- **CI only builds and unit-tests the tool.** Nobody notices there when a new version of zappaz-lite breaks `replay-lite.ts`.
