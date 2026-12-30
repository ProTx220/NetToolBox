package rostest

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"nettoolbox/internal/drivers/routeros/api"
)

// The scheduler and loading a backup, and what makes the router refuse new connections: enough to cut
// oneself off and to see the router come back by itself.

// Everything is what a scheduler entry of a user of the group "full" may do.
const Everything = "ftp,reboot,read,write,policy,test,password,sniff,sensitive,romon"

type saved struct {
	password, identity string
	st                 store
}

type entry struct {
	it    map[string]string
	timer *time.Timer
}

func (st store) clone() store {
	out := store{lists: map[string][]map[string]string{}, single: map[string]map[string]string{}, next: st.next}
	for k, l := range st.lists {
		for _, it := range l {
			out.lists[k] = append(out.lists[k], maps.Clone(it))
		}
	}
	for k, v := range st.single {
		out.single[k] = maps.Clone(v)
	}
	return out
}

// Scheduled lists the names of the scheduler entries.
func (s *Server) Scheduled() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, e := range s.sched {
		out = append(out, e.it["name"])
	}
	return out
}

// Entries gives the entries of a settings menu.
func (s *Server) Entries(menu string) []map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initStore()
	return s.st.clone().lists[menu]
}

// Fire runs the scheduler entries now, as a jump of the clock would.
func (s *Server) Fire() {
	s.mu.Lock()
	list := slices.Clone(s.sched)
	s.mu.Unlock()
	for _, e := range list {
		s.fire(e)
	}
}

func (s *Server) schedulerCommand(cmd string, args map[string]string) (items []map[string]string, done map[string]string, trap *api.Error, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch cmd {
	case "/system/scheduler/print":
		for _, e := range s.sched {
			items = append(items, maps.Clone(e.it))
		}
		return items, nil, nil, true
	case "/system/scheduler/add":
		every, err := time.ParseDuration(args["interval"])
		if err != nil {
			return nil, nil, &api.Error{Category: 1, Message: "invalid value of interval, invalid time value for argument time"}, true
		}
		s.nextEntry++
		it := maps.Clone(args)
		it[".id"], it["policy"] = fmt.Sprintf("*%X", s.nextEntry), s.Policy
		if s.Policy == "" {
			it["policy"] = Everything
		}
		e := &entry{it: it}
		if every > 0 {
			e.timer = time.AfterFunc(every, func() { s.fire(e) })
		}
		s.sched = append(s.sched, e)
		return nil, map[string]string{"ret": it[".id"]}, nil, true
	case "/system/scheduler/remove":
		for i, e := range s.sched {
			if e.it[".id"] == args[".id"] {
				s.unschedule(i)
				return nil, nil, nil, true
			}
		}
		return nil, nil, &api.Error{Category: 1, Message: "no such item"}, true
	}
	return nil, nil, nil, false
}

func (s *Server) unschedule(i int) {
	if t := s.sched[i].timer; t != nil {
		t.Stop()
	}
	s.sched = slices.Delete(slices.Clone(s.sched), i, i+1)
}

var (
	removeRe = regexp.MustCompile(`^/system scheduler remove \[find name="([^"]+)"\]$`)
	loadRe   = regexp.MustCompile(`^/system backup load name="([^"]+)" password="([^"]*)"$`)
)

// fire runs what an entry is for; it knows only the two commands above.
func (s *Server) fire(e *entry) {
	s.mu.Lock()
	if !slices.Contains(s.sched, e) {
		s.mu.Unlock()
		return
	}
	for _, line := range strings.Split(e.it["on-event"], "; ") {
		if m := removeRe.FindStringSubmatch(line); m != nil {
			if i := slices.IndexFunc(s.sched, func(o *entry) bool { return o.it["name"] == m[1] }); i >= 0 {
				s.unschedule(i)
			}
		}
		if m := loadRe.FindStringSubmatch(line); m != nil {
			f := s.fs.files[m[1]+".backup"]
			if f == nil || f.saved == nil || f.saved.password != m[2] {
				continue
			}
			s.st, s.Identity = f.saved.st.clone(), f.saved.identity
			for len(s.sched) > 0 { // none of them is in the backup
				s.unschedule(0)
			}
			s.mu.Unlock()
			s.reboot()
			return
		}
	}
	s.mu.Unlock()
}

// refuses tells whether a new connection to the API gets through. Those that are open stay: the firewall
// accepts what is established. Called with s.mu held.
func (s *Server) refuses() bool {
	s.initStore()
	for _, sv := range s.st.lists["ip/service"] {
		if sv["name"] == "api" && (yes(sv["disabled"]) || sv["port"] != "8728") {
			return true
		}
	}
	for _, r := range s.st.lists["ip/firewall/filter"] {
		if r["chain"] != "input" || yes(r["disabled"]) {
			continue
		}
		hits := true
		for k, v := range r {
			switch k {
			case "connection-state":
				hits = hits && slices.Contains(strings.Split(v, ","), "new")
			case "protocol":
				hits = hits && v == "tcp"
			case "in-interface":
				hits = hits && v == "bridge"
			case "src-address", "dst-address", "src-port", "dst-port":
				hits = hits && v == ""
			}
		}
		if hits {
			return r["action"] != "accept"
		}
	}
	return false
}
