package workspace

import "strings"

type cpuSample struct {
	System *uint64 `json:"system_cpu_usage"`
	Online uint64  `json:"online_cpus"`
	Usage  struct {
		Total  *uint64  `json:"total_usage"`
		PerCPU []uint64 `json:"percpu_usage"`
	} `json:"cpu_usage"`
}
type dockerSample struct {
	CPU      cpuSample                      `json:"cpu_stats"`
	Previous cpuSample                      `json:"precpu_stats"`
	Memory   struct{ Usage, Limit *uint64 } `json:"memory_stats"`
	Networks map[string]struct {
		RX *uint64 `json:"rx_bytes"`
		TX *uint64 `json:"tx_bytes"`
	}
	Block struct {
		Counters []struct {
			Op    string
			Value uint64
		} `json:"io_service_bytes_recursive"`
	} `json:"blkio_stats"`
	Pids struct{ Current *uint64 } `json:"pids_stats"`
}

func (v dockerSample) metrics() Object {
	out := Object{"CPU %": nil, "RAM B": v.Memory.Usage, "RAM limit B": v.Memory.Limit, "PIDs": v.Pids.Current, "RX B": nil, "TX B": nil, "Block read B": nil, "Block write B": nil}
	a, b := v.CPU, v.Previous
	online := a.Online
	if online == 0 {
		online = uint64(len(a.Usage.PerCPU))
	}
	if online > 0 && a.System != nil && b.System != nil && a.Usage.Total != nil && b.Usage.Total != nil && *a.System > *b.System && *a.Usage.Total >= *b.Usage.Total {
		out["CPU %"] = 100 * float64(online) * float64(*a.Usage.Total-*b.Usage.Total) / float64(*a.System-*b.System)
	}
	var rx, tx uint64
	complete := len(v.Networks) > 0
	for _, n := range v.Networks {
		if n.RX == nil || n.TX == nil {
			complete = false
			break
		}
		rx += *n.RX
		tx += *n.TX
	}
	if complete {
		out["RX B"] = rx
		out["TX B"] = tx
	}
	for _, counter := range v.Block.Counters {
		op := strings.ToLower(counter.Op)
		if op == "read" || op == "write" {
			k := "Block " + op + " B"
			old, _ := out[k].(uint64)
			out[k] = old + counter.Value
		}
	}
	return out
}
