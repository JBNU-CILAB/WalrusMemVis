# walrusmemvis

Renders the memory page access counts in a walrus profile (`walrus.profile`) as an SVG heatmap.

## Build

Requires Go 1.27 or later (see `go.mod`). No external dependencies.

```bash
go build -o walrusmemvis .
```

## Usage

```bash
walrusmemvis [flags] walrus.profile

# All accesses of the most accessed memory, log color scale
./walrusmemvis -o mem.svg walrus.profile

# Writes only, light theme
./walrusmemvis -o writes.svg -kind write -theme light walrus.profile

# Zoom into an address range
./walrusmemvis -o zoom.svg -addr-min 0x28000 -addr-max 0x34000 walrus.profile

# Whole memory, snapshot index on the x axis, linear color scale
./walrusmemvis -o full.svg -full -x snapshot -scale linear walrus.profile

# Page-policy (sink/pcy) profile, including segments that only have totals
./walrusmemvis -o sparse.svg -cold spread pcy.profile

# Monospace labels
./walrusmemvis -o mono.svg -font monospace walrus.profile
```
