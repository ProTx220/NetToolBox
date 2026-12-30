package main

import (
	"context"
	"path/filepath"
	_ "time/tzdata" // the container image has no time zones, and backups follow local time

	_ "nettoolbox/internal/drivers/airos"
	_ "nettoolbox/internal/drivers/routeros" // built-in drivers register themselves
	"nettoolbox/internal/drivers/rutos"
	_ "nettoolbox/internal/drivers/snmp"
	_ "nettoolbox/internal/drivers/uisp"
	_ "nettoolbox/internal/drivers/unifi"

	"nettoolbox/internal/alerts"
	"nettoolbox/internal/backups"
	"nettoolbox/internal/bulk"
	"nettoolbox/internal/configs"
	"nettoolbox/internal/exposure"
	"nettoolbox/internal/inbox"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/monitor"
	"nettoolbox/internal/policy"
	"nettoolbox/internal/reports"
	"nettoolbox/internal/secrets"
	"nettoolbox/internal/snapshots"
	"nettoolbox/internal/speedtest"
	"nettoolbox/internal/syslog"
	"nettoolbox/internal/templates"
	"nettoolbox/internal/terminal"
	"nettoolbox/internal/tiles"
	"nettoolbox/internal/topology"
	"nettoolbox/internal/trends"
	"nettoolbox/internal/updates"
	"nettoolbox/internal/vulns"
)

type core struct {
	store *inventory.Store
	mon   *monitor.Manager
	snaps *snapshots.Service
	cfgs  *configs.Store
	speed *speedtest.Service
	warn  *alerts.Service
	backs *backups.Service
	jobs  *bulk.Service
	topo  *topology.Service
	land  *tiles.Service
	tmpl  *templates.Service
	upd   *updates.Service
	weak  *vulns.Service
	open  *exposure.Service
	rules *policy.Keeper
	logs  *syslog.Service
	reps  *reports.Service
	trend *trends.Service
	inbox *inbox.Service
	box   *secrets.Box
}

// openCore opens the secret box and what is kept in the data folder. protect: wrap the master key
// with the OS user's credentials (desktop on Windows).
func openCore(dataDir string, protect bool) (*core, error) {
	rutos.SetSpecDir(filepath.Join(dataDir, "specs"))
	box, err := secrets.Open(dataDir, protect)
	if err != nil {
		return nil, err
	}
	store, err := inventory.Open(dataDir, box)
	if err != nil {
		return nil, err
	}
	mon := monitor.New(store)
	speed, err := speedtest.New(dataDir, mon)
	if err != nil {
		return nil, err
	}
	warn, err := alerts.New(dataDir, box, store, mon)
	if err != nil {
		return nil, err
	}
	c := &core{box: box, store: store, mon: mon, trend: trends.New(dataDir, store, mon), snaps: snapshots.New(dataDir, box, mon), cfgs: configs.New(dataDir, box), speed: speed, warn: warn}
	c.backs, err = backups.New(dataDir, backups.Deps{Box: box, Store: store, Monitor: mon, Configs: c.cfgs, Snaps: c.snaps, Alerts: warn})
	if err != nil {
		return nil, err
	}
	if c.tmpl, err = templates.New(dataDir, templates.Deps{Box: box, Store: store, Monitor: mon, Alerts: warn}); err != nil {
		return nil, err
	}
	if c.topo, err = topology.New(dataDir, store, mon); err != nil {
		return nil, err
	}
	if c.land, err = tiles.New(dataDir, box, version); err != nil {
		return nil, err
	}
	if c.inbox, err = inbox.New(dataDir, inbox.Deps{Store: store, Map: c.topo, Alerts: warn}); err != nil {
		return nil, err
	}
	if c.upd, err = updates.New(dataDir, updates.Deps{Store: store, Monitor: mon}); err != nil {
		return nil, err
	}
	if c.weak, err = vulns.New(dataDir, vulns.Deps{Store: store, Monitor: mon, Updates: c.upd, Alerts: warn}); err != nil {
		return nil, err
	}
	if c.open, err = exposure.New(dataDir, exposure.Deps{Store: store, Monitor: mon, Alerts: warn}); err != nil {
		return nil, err
	}
	if c.logs, err = syslog.New(dataDir, syslog.Deps{Store: store, Monitor: mon, Alerts: warn, Ends: c.topo.Ends}); err != nil {
		return nil, err
	}
	if c.rules, err = policy.New(dataDir, policy.Deps{Store: store, Monitor: mon, Exposure: c.open, Vulns: c.weak, Updates: c.upd, Backups: c.backs, Templates: c.tmpl}); err != nil {
		return nil, err
	}
	if c.reps, err = reports.New(dataDir, reports.Deps{Store: store, Monitor: mon, Planned: c.upd.Within, Alerts: warn, Vulns: c.weak, Exposure: c.open, Updates: c.upd, Backups: c.backs, Templates: c.tmpl, Policy: c.rules}); err != nil {
		return nil, err
	}
	warn.Quiet = c.upd.Quiet
	c.jobs, err = bulk.New(dataDir, bulk.Deps{Templates: c.tmpl, Windows: c.upd, Tree: c.topo.Tree, Box: box, Store: store, Monitor: mon, Alerts: warn,
		Keys: terminal.NewKeys(filepath.Join(dataDir, "known_hosts")), Backup: c.backs.Make})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// start runs the background work; the returned function ends it and writes what is not saved yet.
func (c *core) start() (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { // first, so it misses no poll
		defer close(done)
		c.warn.Run(ctx)
	}()
	reps := make(chan struct{})
	go func() {
		defer close(reps)
		c.reps.Run(ctx)
	}()
	trend := make(chan struct{})
	go func() {
		defer close(trend)
		c.trend.Run(ctx)
	}()
	go c.mon.Run(ctx)
	backs := make(chan struct{})
	go func() {
		defer close(backs)
		c.backs.Run(ctx)
	}()
	jobs := make(chan struct{})
	go func() {
		defer close(jobs)
		c.jobs.Run(ctx)
	}()
	topo := make(chan struct{})
	go func() {
		defer close(topo)
		c.topo.Run(ctx)
	}()
	found := make(chan struct{})
	go func() {
		defer close(found)
		c.inbox.Run(ctx)
	}()
	tmpl := make(chan struct{})
	go func() {
		defer close(tmpl)
		c.tmpl.Run(ctx)
	}()
	upd := make(chan struct{})
	go func() {
		defer close(upd)
		c.upd.Run(ctx)
	}()
	weak := make(chan struct{})
	go func() {
		defer close(weak)
		c.weak.Run(ctx)
	}()
	open := make(chan struct{})
	go func() {
		defer close(open)
		c.open.Run(ctx)
	}()
	logs := make(chan struct{})
	go func() {
		defer close(logs)
		c.logs.Run(ctx)
	}()
	return func() {
		cancel()
		<-trend
		<-reps
		<-logs
		<-open
		<-weak
		<-upd
		<-tmpl
		<-found
		<-topo
		<-jobs
		<-backs
		<-done
	}
}
