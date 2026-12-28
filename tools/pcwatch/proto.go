package main

const version = "1"

// Sample is one JSON line from the collector. Sections that were not read on
// this tick are nil and the dashboard keeps the previous value.
type Sample struct {
	Hello *Hello  `json:"hello,omitempty"`
	Pong  int     `json:"pong,omitempty"`
	Up    float64 `json:"up,omitempty"`
	CPU   *CPU    `json:"cpu,omitempty"`
	Mem   *Mem    `json:"mem,omitempty"`
	GPU   *GPU    `json:"gpu,omitempty"`
	IO    *IO     `json:"io,omitempty"`
	Mid   *Mid    `json:"mid,omitempty"`
	Model *Models `json:"model,omitempty"`
	Slow  *Slow   `json:"slow,omitempty"`
}

type Hello struct {
	Version string `json:"v"`
	Host    string `json:"host"`
	CPU     string `json:"cpu"`
}

type CPU struct {
	Load  float64 `json:"load"`
	Cores []int   `json:"cores"`
	Temp  float64 `json:"temp"`
}

type Mem struct {
	Total   uint64  `json:"total"`
	Avail   uint64  `json:"avail"`
	SwapT   uint64  `json:"swap_total"`
	SwapF   uint64  `json:"swap_free"`
	Stalled float64 `json:"psi"` // % of the last 10s some task waited on memory
}

type GPU struct {
	Name   string  `json:"name"`
	Asleep bool    `json:"asleep,omitempty"`
	Busy   float64 `json:"busy"`
	Edge   float64 `json:"edge"`
	Hot    float64 `json:"hot"`
	MemT   float64 `json:"mem_temp"`
	Watts  float64 `json:"w"`
	Cap    float64 `json:"cap"`
	SCLK   float64 `json:"sclk"` // MHz
	MCLK   float64 `json:"mclk"`
	Fan    int     `json:"fan"`
	VUsed  uint64  `json:"vused"`
	VTotal uint64  `json:"vtotal"`
}

type IO struct {
	Read  float64 `json:"r"` // bytes/s
	Write float64 `json:"w"`
	Temp  float64 `json:"temp"`
	If    string  `json:"if"`
	Rx    float64 `json:"rx"`
	Tx    float64 `json:"tx"`
}

type Proc struct {
	Pid  int     `json:"pid"`
	Name string  `json:"n"`
	CPU  float64 `json:"c"`
	RSS  uint64  `json:"m"`
}

type Mid struct {
	MHz    float64 `json:"mhz"`
	Fans   []int   `json:"fans"`
	ByCPU  []Proc  `json:"by_cpu"`
	ByMem  []Proc  `json:"by_mem"`
	NProcs int     `json:"nprocs"`
}

type Models struct {
	List []Model `json:"list"`
}

type Model struct {
	Name   string  `json:"name"`
	State  string  `json:"state"` // idle, busy, up, down
	Phase  string  `json:"phase,omitempty"`
	TokS   float64 `json:"toks,omitempty"`
	Last   float64 `json:"last,omitempty"`
	Queued int     `json:"queued,omitempty"`
	Ctx    int     `json:"ctx,omitempty"`
	CtxMax int     `json:"ctxmax,omitempty"`
}

type Slow struct {
	Used       uint64      `json:"used"`
	Size       uint64      `json:"size"`
	Containers []Container `json:"containers"`
	Failed     []string    `json:"failed"`
}

type Container struct {
	Name   string `json:"n"`
	State  string `json:"s"`
	Status string `json:"t"`
}
