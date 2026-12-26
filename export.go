package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type exportRow struct {
	IP,Name,Notes,PTR,MAC,Vendor,Status,Hint,Observed string
	Port int
	Duration int64
}

func exportRows(r report) []exportRow {
	rows:=make([]exportRow,0,len(r.Results))
	for _,v:=range r.Results {
		d:=r.Devices[v.IP]
		rows=append(rows,exportRow{IP:v.IP,Name:d.Name,Notes:d.Notes,PTR:r.Hostnames[v.IP],MAC:d.MAC,Vendor:d.Vendor,
			Port:v.Port,Status:v.Status,Hint:v.ServiceHint,Observed:v.ObservedService,Duration:v.DurationMS})
	}
	return rows
}

func safeCell(s string) string {
	trim:=strings.TrimLeft(s," \t\r\n")
	if trim!="" && strings.ContainsRune("=+-@",rune(trim[0])) {return "'"+s}
	if strings.HasPrefix(s,"\t") || strings.HasPrefix(s,"\r") {return "'"+s}
	return s
}

func writeCSV(w io.Writer,r report) error {
	c:=csv.NewWriter(w)
	if err:=c.Write([]string{"target","ip","name","notes","ptr","mac","vendor","port","status","service_hint","observed_service","duration_ms"});err!=nil{return err}
	for _,v:=range exportRows(r) {
		values:=[]string{r.Target,v.IP,v.Name,v.Notes,v.PTR,v.MAC,v.Vendor,strconv.Itoa(v.Port),v.Status,v.Hint,v.Observed,strconv.FormatInt(v.Duration,10)}
		for i:=range values {values[i]=safeCell(values[i])}
		if err:=c.Write(values);err!=nil {return err}
	}
	c.Flush()
	return c.Error()
}

const htmlReport=`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>NetScout scan report</title><style>
:root{font-family:system-ui,sans-serif;color:#e1e9f0;background:#121923;color-scheme:dark}
body{max-width:1400px;margin:40px auto;padding:0 22px}h1{font-size:2rem;color:#78ddb5;margin-bottom:4px}
p{color:#b5c5d6}section{border:1px solid #344456;border-radius:8px;padding:16px;margin:22px 0}
.stats{display:flex;gap:24px;flex-wrap:wrap}.stats b{font-size:1.6rem;display:block;color:#78ddb5}
table{width:100%;border-collapse:collapse;font-size:.84rem}td,th{text-align:left;padding:9px;border-bottom:1px solid #334252;vertical-align:top;overflow-wrap:anywhere}th{background:#202e40}tr.open td:nth-child(7){color:#78ddb5}small{color:#b5c5d6}.scroll{overflow:auto}
@media print{:root{color:#111;background:white;color-scheme:light}p,small{color:#555}h1,.stats b{color:#154e37}th{background:#eee}}
</style></head><body>
<h1>NetScout — scan report</h1><p>{{.Report.Target}} · {{.When}} · v{{.Report.Version}}</p>
<section class="stats"><div><b>{{.Report.Hosts}}</b>Targets</div><div><b>{{.Report.Open}}</b>Open ports</div><div><b>{{.Report.Completed}} / {{.Report.Planned}}</b>Completed</div><div><b>{{.Report.ServiceChecks}}</b>Service checks</div></section>
<section><h2>TCP observations</h2><p>Port-based hints and observed protocol responses are different. Missing responses do not establish a host is offline. MAC and PTR information is best effort.</p>
<div class="scroll"><table><thead><tr><th>IP</th><th>Device / PTR</th><th>MAC</th><th>Vendor</th><th>Notes</th><th>Port</th><th>Status</th><th>Port hint</th><th>Observed</th><th>ms</th></tr></thead><tbody>
{{range .Rows}}<tr class="{{.Status}}"><td>{{.IP}}</td><td>{{.Name}}<br><small>{{.PTR}}</small></td><td>{{.MAC}}</td><td>{{.Vendor}}</td><td>{{.Notes}}</td><td>{{.Port}}</td><td>{{.Status}}</td><td>{{.Hint}}</td><td>{{.Observed}}</td><td>{{.Duration}}</td></tr>{{end}}
</tbody></table></div></section></body></html>`

func writeHTML(w io.Writer,r report) error {
	t,err:=template.New("report").Parse(htmlReport)
	if err!=nil {return err}
	return t.Execute(w,struct{Report report;When string;Rows []exportRow}{r,time.Now().Format(time.RFC3339),exportRows(r)})
}

func saveFormat(r report,format string) tea.Cmd {
	return func() tea.Msg {
		f,err:=os.CreateTemp(".","netscout-"+time.Now().Format("20060102-150405")+"-*."+format)
		if err!=nil{return saveFinished{err:err}}
		switch format {
		case "json":
			e:=json.NewEncoder(f);e.SetIndent("","  ");err=e.Encode(r)
		case "csv":err=writeCSV(f,r)
		case "html":err=writeHTML(f,r)
		default:err=fmt.Errorf("unknown report format")
		}
		if closeErr:=f.Close();err==nil{err=closeErr}
		if err!=nil {os.Remove(f.Name());return saveFinished{err:err}}
		return saveFinished{path:f.Name()}
	}
}
