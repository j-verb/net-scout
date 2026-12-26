package main

import (
	"context"
	"net"
	"net/netip"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

type networkChoice struct {
	target, label string
	priority int
}

// Limit automatic suggestions to at most a /24 around the local address.
func localTarget(p netip.Prefix) string {
	if p.Bits() < 24 { p = netip.PrefixFrom(p.Addr(),24) }
	return p.Masked().String()
}

func localNetworks() []networkChoice {
	ifaces, _ := net.Interfaces()
	defaultIf := ""
	if data,err := os.ReadFile("/proc/net/route"); err == nil {
		for _,line := range strings.Split(string(data),"\n") {
			f := strings.Fields(line)
			if len(f)>2 && f[1]=="00000000" { defaultIf=f[0]; break }
		}
	}
	out := []networkChoice{}
	seen := map[string]bool{}
	for _,i := range ifaces {
		if i.Flags&net.FlagUp==0 || i.Flags&net.FlagLoopback!=0 {continue}
		addrs,_ := i.Addrs()
		for _,a := range addrs {
			p,err := netip.ParsePrefix(a.String())
			if err!=nil || !p.Addr().Is4() || p.Addr().IsLinkLocalUnicast() || !p.Addr().IsGlobalUnicast() {continue}
			target := localTarget(p)
			if seen[target] {continue}
			seen[target] = true
			priority := 0
			if p.Addr().IsPrivate() {priority+=10}
			if i.Name==defaultIf {priority+=100}
			for _,prefix := range []string{"docker","veth","virbr","br-","tun","wg","tailscale"} {
				if strings.HasPrefix(i.Name,prefix) {priority-=20;break}
			}
			out=append(out,networkChoice{target:target,label:i.Name+" · "+p.Addr().String(),priority:priority})
		}
	}
	sort.SliceStable(out,func(i,j int) bool {return out[i].priority>out[j].priority})
	out=append(out,networkChoice{target:"127.0.0.1",label:"loopback · this computer",priority:-1000})
	return out
}

// Reverse lookup is bounded and cached for this dashboard target. A PTR is only a hint.
func resolveNames(ctx context.Context, hosts []hostView, old map[string]string) map[string]string {
	names:=make(map[string]string,len(old))
	for ip,name:=range old {names[ip]=name}
	jobs:=make(chan string)
	type answer struct{ip,name string}
	out:=make(chan answer)
	var wg sync.WaitGroup
	for n:=0;n<12;n++ {
		wg.Add(1)
		go func(){
			defer wg.Done()
			for ip:=range jobs {
				q,cancel:=context.WithTimeout(ctx,800*time.Millisecond)
				ptr,err:=net.DefaultResolver.LookupAddr(q,ip)
				cancel()
				name:=""
				if err==nil && len(ptr)>0 {name=cleanText(strings.TrimSuffix(ptr[0],"."))}
				out<-answer{ip,name}
			}
		}()
	}
	go func(){
		defer close(jobs)
		for _,h:=range hosts {
			if !h.responded {continue}
			if _,ok:=old[h.ip];ok {continue}
			select {case jobs<-h.ip:case <-ctx.Done():return}
		}
	}()
	go func(){wg.Wait();close(out)}()
	for a:=range out {names[a.ip]=a.name}
	return names
}
