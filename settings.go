package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type settingsForm struct {
	values [5]string
	field int
	choices []networkChoice
	choice int
	ready, validating bool
	err string
	profile string
	identify bool
}
var fieldNames=[]string{"Target / subnet","TCP ports","Refresh delay","Workers","TCP timeout"}

type configChecked struct {
	cfg dashboardConfig
	err error
}

func newForm(cfg dashboardConfig, initial bool) settingsForm {
	choices:=localNetworks()
	target:=cfg.target
	if target=="" {target=choices[0].target}
	return settingsForm{
		values:[5]string{target,portText(cfg.ports),cfg.interval.String(),strconv.Itoa(cfg.workers),cfg.timeout.String()},
		choices:choices,ready:!initial,profile:cfg.profile,identify:cfg.identify,
	}
}

func (f settingsForm) validate(ctx context.Context, base dashboardConfig) tea.Cmd {
	return func() tea.Msg {
		fail:=func(err error) tea.Msg{return configChecked{err:err}}
		base.target=strings.TrimSpace(f.values[0])
		if base.target=="" {return fail(fmt.Errorf("enter a target"))}
		ports,err:=parsePorts(f.values[1]); if err!=nil {return fail(err)}
		interval,err:=time.ParseDuration(f.values[2])
		if err!=nil || interval<5*time.Second || interval>24*time.Hour {return fail(fmt.Errorf("refresh must be 5s–24h"))}
		workers,err:=strconv.Atoi(strings.TrimSpace(f.values[3]))
		if err!=nil || workers<1 || workers>64 {return fail(fmt.Errorf("workers must be 1–64"))}
		timeout,err:=time.ParseDuration(f.values[4])
		if err!=nil || timeout<50*time.Millisecond || timeout>30*time.Second {return fail(fmt.Errorf("timeout must be 50ms–30s"))}
		q,cancel:=context.WithTimeout(ctx,10*time.Second)
		defer cancel()
		ips,err:=targets(q,base.target)
		if err!=nil {return fail(err)}
		if len(ips)*len(ports)>100000 {return fail(fmt.Errorf("scan exceeds 100,000 attempts; reduce targets or ports"))}
		base.ips,base.ports,base.interval,base.workers,base.timeout=ips,ports,interval,workers,timeout
		base.identify=f.identify
		base.profile=f.profile
		return configChecked{cfg:base}
	}
}

func (f *settingsForm) cycleProfile(){
	index:=-1
	for i,p:=range profiles {if p.name==f.profile {index=i;break}}
	if index==len(profiles)-1 {f.profile="custom";return}
	p:=profiles[index+1]
	f.profile=p.name
	f.values[1],f.values[2],f.values[3],f.values[4]=p.ports,p.interval,p.workers,p.timeout
	f.identify=p.identify
}
