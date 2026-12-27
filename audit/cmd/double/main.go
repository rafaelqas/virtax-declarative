//go:build audit

// Command double serves the audit double on HOST:7400 and a small JSON side
// channel on a random loopback port, printed on stdout, for the fake vx.
package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"

	"virtax-declarative/audit/double"
	v "virtax-declarative/internal/proto/machine"
)

func main() {
	s := double.New()
	if err := json.Unmarshal([]byte(os.Args[2]), &s.Faults); err != nil {
		panic(err)
	}
	// A disk that belongs to somebody else, for --external-disk.
	s.Disks["external"] = &v.Disk{Id: "external", Name: "theirs", Size: 5 << 30, Ready: true}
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
	http.HandleFunc("/dump", func(w http.ResponseWriter, _ *http.Request) {
		s.Lock()
		defer s.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"networks": s.Networks, "disks": s.Disks, "machines": s.Machines, "points": s.Points, "guests": s.Guests, "writes": s.Writes})
	})
	// Another tenant's change, or damage done by the thing under test.
	http.HandleFunc("/damage-external", func(http.ResponseWriter, *http.Request) {
		s.Lock()
		defer s.Unlock()
		s.Disks["external"].Name, s.Disks["external"].Size = "overwritten", 9<<30
	})
	http.Serve(l, nil)
}

func values[T any](m map[string]T) []any {
	all := []any{}
	for _, o := range m {
		all = append(all, o)
	}
	return all
}

func vx(s *double.Server, a []string) (string, int) {
	switch {
	case a[0] == "version":
		return `{"release":"v0.1.21","commit":"double"}`, 0
	case len(a) == 3 && a[0] == "--json" && a[2] == "list":
		var all []any
		switch a[1] {
		case "network":
			all = values(s.Networks)
		case "disk":
			all = values(s.Disks)
		case "machine":
			all = values(s.Machines)
		case "point":
			all = values(s.Points)
		}
		out, _ := json.Marshal(map[string]any{a[1] + "s": all})
		return string(out), 0
	case a[0] == "disk" && a[1] == "get" && s.Disks[a[2]] != nil:
		return a[2], 0
	case a[0] == "network" && a[1] == "update" && s.Networks[a[2]] != nil:
		s.Networks[a[2]].Name = a[4]
		return a[2], 0
	case a[0] == "machine" && a[1] == "exec":
		g, vm := s.Guests[a[2]], s.Machines[a[2]]
		if g == nil || vm.Phase != v.Phase_PHASE_RUNNING {
			return "", 1
		}
		cmd := a[8:] // machine exec ID --timeout 10s -- redis-cli --raw CMD
		switch cmd[0] {
		case "INFO":
			return "run_id:" + g.RunID + "\r\n", 0
		case "SET":
			g.KV[cmd[1]] = cmd[2]
			return "OK\n", 0
		case "GET":
			return g.KV[cmd[1]] + "\n", 0
		}
	}
	return "unsupported: " + fmt.Sprint(a), 1
}
