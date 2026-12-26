package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type deviceRecord struct {
	Target string `json:"target"`
	IP string `json:"ip"`
	Name string `json:"name,omitempty"`
	Notes string `json:"notes,omitempty"`
	PTR string `json:"ptr,omitempty"`
	MAC string `json:"mac,omitempty"`
	Vendor string `json:"vendor,omitempty"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen time.Time `json:"last_seen"`
	Expected []int `json:"expected_ports,omitempty"`
	Observed map[int]string `json:"observed_ports,omitempty"`
}
type deviceStore map[string]deviceRecord
type neighborInfo struct{ MAC, Vendor string }

func deviceKey(target,ip string) string { return target+"|"+ip }
func defaultInventoryPath() string {
	p:=defaultHistoryPath()
	if p=="" {return ""}
	return filepath.Join(filepath.Dir(p),"inventory.json")
}

func loadInventory(path string) (deviceStore,error) {
	records:=deviceStore{}
	if path=="" {return records,nil}
	b,err:=os.ReadFile(path)
	if os.IsNotExist(err) {return records,nil}
	if err!=nil {return records,err}
	if err=json.Unmarshal(b,&records);err!=nil {return deviceStore{},err}
	if records==nil {records=deviceStore{}}
	return records,nil
}

func saveInventory(path string, records deviceStore) error {
	if path=="" {return nil}
	if err:=os.MkdirAll(filepath.Dir(path),0700);err!=nil {return err}
	f,err:=os.CreateTemp(filepath.Dir(path),".inventory-*.tmp")
	if err!=nil {return err}
	defer os.Remove(f.Name())
	enc:=json.NewEncoder(f);enc.SetIndent("","  ")
	err=enc.Encode(records)
	if closeErr:=f.Close();err==nil {err=closeErr}
	if err!=nil {return err}
	return os.Rename(f.Name(),path)
}

func parseMAC(s string) string {
	m,err:=net.ParseMAC(s)
	if err!=nil || len(m)!=6 || m[0]&1!=0 {return ""}
	allZero:=true;for _,b:=range m {if b!=0 {allZero=false}}
	if allZero {return ""}
	return strings.ToUpper(m.String())
}

func parseARP(data string) map[string]string {
	out:=map[string]string{}
	for _,line:=range strings.Split(data,"\n"){
		f:=strings.Fields(line)
		if len(f)<6 || net.ParseIP(f[0])==nil {continue}
		flags,err:=strconv.ParseUint(f[2],0,32)
		if err!=nil || flags&2==0 {continue}
		if m:=parseMAC(f[3]);m!="" {out[f[0]]=m}
	}
	return out
}

func vendorFor(mac string,db map[string]string) string {
	m,err:=net.ParseMAC(mac)
	if err!=nil || len(m)!=6 {return ""}
	if m[0]&2!=0 {return "Locally administered"}
	key:=strings.ToUpper(strings.ReplaceAll(mac,":",""))
	if len(key)>=6 {return db[key[:6]]}
	return ""
}

func readOUI() map[string]string {
	db:=map[string]string{}
	for _,path:=range []string{"/usr/share/ieee-data/oui.txt","/usr/share/misc/oui.txt","/usr/share/nmap/nmap-mac-prefixes"} {
		f,err:=os.Open(path);if err!=nil {continue}
		s:=bufio.NewScanner(f)
		for s.Scan(){
			line:=strings.TrimSpace(s.Text())
			if strings.Contains(line,"(hex)") {
				parts:=strings.SplitN(line,"(hex)",2)
				k:=strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(parts[0]),"-",""))
				if len(k)==6 {db[k]=strings.TrimSpace(parts[1])}
			} else if strings.HasSuffix(path,"nmap-mac-prefixes") {
				parts:=strings.Fields(line)
				if len(parts)>1 && len(parts[0])==6 {db[strings.ToUpper(parts[0])]=strings.Join(parts[1:]," ")}
			}
		}
		f.Close()
	}
	return db
}

func neighbors() map[string]neighborInfo {
	arp:=map[string]string{}
	if data,err:=os.ReadFile("/proc/net/arp");err==nil {arp=parseARP(string(data))}
	ifaces,_:=net.Interfaces()
	for _,iface:=range ifaces {
		mac:=parseMAC(iface.HardwareAddr.String())
		if mac=="" {continue}
		addrs,_:=iface.Addrs()
		for _,a:=range addrs {
			ip,_,err:=net.ParseCIDR(a.String())
			if err==nil {arp[ip.String()]=mac}
		}
	}
	db:=readOUI()
	out:=map[string]neighborInfo{}
	for ip,mac:=range arp {out[ip]=neighborInfo{MAC:mac,Vendor:vendorFor(mac,db)}}
	return out
}

func containsPort(ports []int,p int) bool {
	for _,v:=range ports {if v==p {return true}}
	return false
}

func inventoryUpdate(records deviceStore,target string,hosts []hostView,names map[string]string,links map[string]neighborInfo,now time.Time) ([]string,map[string]bool) {
	alerts:=[]string{}
	flagged:=map[string]bool{}
	for _,host:=range hosts {
		if !host.responded {continue}
		key:=deviceKey(target,host.ip)
		d,known:=records[key]
		alert:=func(s string){alerts=append(alerts,"ALERT "+host.ip+" "+s);flagged[host.ip]=true}
		if !known {
			d=deviceRecord{Target:target,IP:host.ip,FirstSeen:now,Observed:map[int]string{}}
			alert("new responding device")
		}
		if d.Observed==nil {d.Observed=map[int]string{}}
		if link,ok:=links[host.ip];ok {
			if d.MAC!="" && link.MAC!=d.MAC {
				alert("MAC changed; check device identity")
			}
			d.MAC,d.Vendor=link.MAC,link.Vendor
		}
		if n:=names[host.ip];n!="" {d.PTR=n}
		d.LastSeen=now
		for _,r:=range host.results {
			old,seen:=d.Observed[r.Port]
			if r.Status=="open" && (!seen || old!="open") {
				if len(d.Expected)>0 && !containsPort(d.Expected,r.Port) {
					alert(fmt.Sprintf("unexpected open TCP %d (outside expected list)",r.Port))
				} else if seen && old!="open" {
					alert(fmt.Sprintf("TCP %d newly observed open",r.Port))
				}
			}
			d.Observed[r.Port]=r.Status
		}
		for _,p:=range host.open {
			if len(d.Expected)>0 && !containsPort(d.Expected,p) {flagged[host.ip]=true}
		}
		records[key]=d
	}
	return alerts,flagged
}

func inventoryKeys(records deviceStore) []string {
	keys:=make([]string,0,len(records))
	for k:=range records {keys=append(keys,k)}
	sort.Strings(keys)
	return keys
}

func inventorySnapshot(records deviceStore,target string,hosts []hostView) map[string]deviceRecord {
	out:=map[string]deviceRecord{}
	for _,h:=range hosts {
		if d,ok:=records[deviceKey(target,h.ip)];ok {
			d.Expected=append([]int(nil),d.Expected...)
			prior:=d.Observed;d.Observed=map[int]string{}
			for p,s:=range prior {d.Observed[p]=s}
			out[h.ip]=d
		}
	}
	return out
}

type deviceEdit struct{
	key string
	values [3]string
	field int
	err string
}

func (m *dashboard) startDeviceEdit(key string) {
	d,ok:=m.inventory[key]
	if !ok {
		m.notice="Device not yet inventoried; wait for a completed responding scan"
		return
	}
	expected:=""
	if len(d.Expected)>0 {expected=portText(d.Expected)}
	m.invEdit=&deviceEdit{key:key,values:[3]string{d.Name,d.Notes,expected}}
}

func (m *dashboard) applyDeviceEdit() error {
	e:=m.invEdit
	d,ok:=m.inventory[e.key]
	if !ok {return fmt.Errorf("device no longer exists")}
	var expected []int
	var err error
	if strings.TrimSpace(e.values[2])!="" {
		expected,err=parsePorts(e.values[2])
		if err!=nil {return err}
	}
	d.Name,d.Notes=cleanText(strings.TrimSpace(e.values[0])),cleanText(strings.TrimSpace(e.values[1]))
	d.Expected=expected
	// Keep the latest scan observations if scanning continued during editing.
	old:=m.inventory[e.key]
	m.inventory[e.key]=d
	if err=saveInventory(m.cfg.inventoryPath,m.inventory);err!=nil {m.inventory[e.key]=old;return err}
	m.notice="Device updated: "+d.IP
	return nil
}
