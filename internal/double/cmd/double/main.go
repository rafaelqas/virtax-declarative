// Command double serves the double on HOST:7400 for scripts/simulate.py. It
// prints the address of a second loopback server, which speaks for the vx client
// and lets the simulation look inside and break things.
package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"virtax-declarative/internal/double"
	c "virtax-declarative/internal/proto/cluster"
	v "virtax-declarative/internal/proto/machine"
)

func main() {
	s := double.New()
	if err := json.Unmarshal([]byte(os.Args[2]), &s.Faults); err != nil {
		panic(err)
	}
	// Objects of somebody else, one of each kind.
	s.Networks["net_theirs"] = &v.Network{Id: "net_theirs", Name: "theirs"}
	s.Disks["dsk_theirs"] = &v.Disk{Id: "dsk_theirs", Name: "theirs", Size: 5 << 30, Ready: true}
	s.Disks["dsk_frozen"] = &v.Disk{Id: "dsk_frozen", Size: 5 << 30, Ready: true, Frozen: true}
	shape := &v.Shape{Cpus: 1, Memory: 1 << 30, Devices: []*v.Device{{Kind: &v.Device_Block{Block: &v.BlockDevice{Name: "boot", Disk: "dsk_theirs"}}}}}
	s.Machines["mch_theirs"] = &c.Placed{Id: "mch_theirs", Name: "theirs", Shape: shape, Phase: v.Phase_PHASE_RUNNING, Wanted: v.Phase_PHASE_RUNNING}
	s.Points["pnt_theirs"] = &v.Point{Id: "pnt_theirs", Name: "theirs", Of: "mch_theirs", Ready: true, Disks: []*v.PointDisk{{Name: "boot", Disk: "dsk_frozen"}}}
	if err := s.Listen(os.Args[1]); err != nil {
		panic(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	fmt.Println(l.Addr())
	http.HandleFunc("/vx", func(w http.ResponseWriter, r *http.Request) {
		var a []string
		json.NewDecoder(r.Body).Decode(&a)
		s.Lock()
		defer s.Unlock()
		out, code := vx(s, a)
		json.NewEncoder(w).Encode(map[string]any{"out": out, "code": code})
	})
	// Faults that start in the middle of a run.
	http.HandleFunc("/fault", func(_ http.ResponseWriter, r *http.Request) {
		s.Lock()
		defer s.Unlock()
		json.NewDecoder(r.Body).Decode(&s.Faults)
	})
	http.HandleFunc("/damage", func(http.ResponseWriter, *http.Request) {
		s.Lock()
		defer s.Unlock()
		s.Disks["dsk_theirs"].Name, s.Disks["dsk_theirs"].Size = "overwritten", 9<<30
	})
	http.HandleFunc("/stranger", func(http.ResponseWriter, *http.Request) {
		s.Lock()
		defer s.Unlock()
		s.Disks["dsk_stranger"] = &v.Disk{Id: "dsk_stranger", Name: "stranger", Size: 1 << 30, Ready: true}
	})
	http.Serve(l, nil)
}

// view is the part of vx --json that scripts/verify.py reads.
func view(o any) map[string]any {
	raw, _ := json.Marshal(o)
	out := map[string]any{}
	json.Unmarshal(raw, &out)
	if vm, ok := o.(*c.Placed); ok {
		out["wanted"] = strings.ToLower(strings.TrimPrefix(vm.Wanted.String(), "PHASE_"))
		out["phase"] = strings.ToLower(strings.TrimPrefix(vm.Phase.String(), "PHASE_"))
	}
	return out
}

func list[T any](key string, all map[string]T) (string, int) {
	out := []any{}
	for _, o := range all {
		out = append(out, view(o))
	}
	text, _ := json.Marshal(map[string]any{key: out})
	return string(text), 0
}

func vx(s *double.Server, a []string) (string, int) {
	switch {
	case strings.Join(a, " ") == "version --json":
		return `{"release":"v0.1.21","commit":"double"}`, 0
	case len(a) == 3 && a[0] == "--json" && a[2] == "list":
		switch a[1] {
		case "network":
			return list("networks", s.Networks)
		case "disk":
			return list("disks", s.Disks)
		case "machine":
			return list("machines", s.Machines)
		case "point":
			return list("points", s.Points)
		}
	case len(a) == 5 && a[0] == "network" && a[1] == "update" && a[3] == "--name" && s.Networks[a[2]] != nil:
		if os.Getenv("DOUBLE_HANG") != "" {
			time.Sleep(time.Minute)
		}
		s.Networks[a[2]].Name = a[4]
		return a[2], 0
	case len(a) > 6 && a[0] == "machine" && a[1] == "exec" && a[3] == "--timeout" && a[5] == "--":
		g, vm := s.Guests[a[2]], s.Machines[a[2]]
		if g == nil || vm.Phase != v.Phase_PHASE_RUNNING {
			return "", 1
		}
		return guest(g, s.Files[vm.Shape.Devices[0].GetBlock().Disk], a[6:])
	}
	return "unsupported: " + fmt.Sprint(a), 2
}

func guest(g *double.Guest, disk map[string]string, a []string) (string, int) {
	line := strings.Join(a, " ")
	switch {
	case line == "redis-cli --raw INFO server":
		return fmt.Sprintf("# Server\r\nrun_id:%s\r\nuptime_in_seconds:%d\r\n", g.RunID, int(time.Since(g.Since).Seconds())), 0
	case strings.HasPrefix(line, "redis-cli --raw SET ") && len(a) == 5:
		g.KV[a[3]] = a[4]
		return "OK\n", 0
	case strings.HasPrefix(line, "redis-cli --raw GET ") && len(a) == 4:
		return g.KV[a[3]] + "\n", 0
	case strings.HasPrefix(line, "redis-cli --raw EXISTS ") && len(a) == 4:
		if _, ok := g.KV[a[3]]; ok {
			return "1\n", 0
		}
		return "0\n", 0
	case line == "stat -f -c %T /var/lib":
		return "ext2/ext3\n", 0
	case line == "sh -c sync && echo 3 > /proc/sys/vm/drop_caches":
		if os.Getenv("DOUBLE_READ_ONLY_PROC") != "" {
			return "", 1
		}
		clear(g.Cache)
		return "", 0
	case strings.HasPrefix(line, "sh -c printf %s '"):
		value, path, ok := strings.Cut(strings.TrimPrefix(line, "sh -c printf %s '"), "' > ")
		path, synced := strings.CutSuffix(path, " && sync")
		if !ok || !synced {
			return "", 1
		}
		g.Cache[path], disk[path] = value, value
		return "", 0
	case len(a) == 2 && a[0] == "cat":
		// A guest does not look at the disk again for a page it still has.
		if x, ok := g.Cache[a[1]]; ok {
			return x, 0
		}
		if x, ok := disk[a[1]]; ok {
			g.Cache[a[1]] = x
			return x, 0
		}
		return "", 1
	}
	return "unsupported: " + line, 2
}
