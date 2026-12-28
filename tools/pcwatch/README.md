# pcwatch

A light, btop-style monitor for a remote Linux PC over SSH. Your machine does
all the drawing; the PC only sends numbers, and only while you are watching.

```text
 homepc  ● live 61ms                                                    ▲ 1  up 1h22m
╭─┐cpu 9800X3D┌─────────────────────────╮╭─┐gpu R9700┌─────────────────────────────╮
│ load                         ⢀⣀⣀⣠⣀⣀⣀⣀ ││ load                          ⣿⣿⣿⣿⣿⣿⣿⣿ │
│ temp                         ⣤⣤⣤⣤⣤⣤⣤⣤ ││ temp                          ⣤⣤⣴⣶⣶⣶⣶⣶ │
│   8%  5.2 GHz                temp 44° ││  99%  208W/210W               fan 2158 │
│ cores ▁▂▁▂▁▁▁▅▁▁▁▁▁▁▁▁                ││ edge 40° hot 60° mem 44° 2842/1258 MHz │
╰───────────────────────────────────────╯╰────────────────────────────────────────╯
```

It shows CPU, GPU, memory, disk, network, processes, fans, failed services and
containers, and raises alerts for heat, low RAM, stopped fans and failures.

## Set up

Needs Go to build, and key-based SSH to the PC (`ssh homepc` must work without
a password prompt). Both machines need the same CPU architecture.

```bash
make install              # this machine, into ~/.local/bin
make deploy HOST=homepc   # the PC, into its ~/.local/bin
```

## Use

```bash
pcwatch            # watch $PCWATCH_HOST, or the SSH host "homepc"
pcwatch mybox      # watch another SSH host
pcwatch --local    # watch this machine
```

| Key | Action |
|---|---|
| `q` | Quit |
| `space` | Pause |
| `s` | Sort processes by CPU or memory |
| `r` | Reconnect now |

## How it works

`pcwatch` runs `pcwatch agent` on the PC over SSH and reads one JSON line per
second. There is no service, open port or root access. The collector exits when
SSH closes, or after 30 seconds without hearing from the dashboard.

| Read every | What |
|---|---|
| 1 s | CPU, memory, GPU, disk and network activity |
| 5 s | Processes, clocks, fans, SSD temperature, model server (2 s while busy) |
| 30 s | Disk space, containers, failed services |

On a Ryzen 7 9800X3D it used about 0.25% of one core and 11 MB of RAM at idle.
`make bench` shows what each reading costs on your hardware.

## Alerts

| Reading | Amber | Red |
|---|---|---|
| CPU | 85°C | 92°C |
| GPU hotspot | 90°C | 105°C |
| GPU memory | 90°C | 102°C |
| SSD | 70°C | 85°C |
| RAM available | 4 GB | 2 GB |
| Disk used | 90% | 95% |

Temperature and RAM alerts must last three seconds. Change the temperature
limits in `limits` in `ui.go`. Alerts only show while pcwatch is open.

## Optional extras

- **Model servers:** reads names and ports from `~/.config/modelctl/models.toml`
  on the PC. Supports `metrics = "strata"` and `"vllm"`; others show only
  whether they are up. The vLLM reader has not been tried on a live server yet.
- **Containers:** needs access to `/var/run/docker.sock`.

Without them, those parts simply stay empty.

## Limits

GPU readings are AMD only. CPU power and detailed SSD health need root, so they
are left out.
