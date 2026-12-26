package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

type historyEntry struct {
	Time time.Time `json:"time"`
	Target string `json:"target"`
	Message string `json:"message"`
}

const historyLimit=300

func cleanText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {return ' '}
		return r
	},s)
}

func defaultHistoryPath() string {
	if state:=os.Getenv("XDG_STATE_HOME");state!="" && filepath.IsAbs(state) {return filepath.Join(state,"netscout","history.jsonl")}
	if home,err:=os.UserHomeDir();err==nil {return filepath.Join(home,".local","state","netscout","history.jsonl")}
	return ""
}

func keepHistory(entries []historyEntry, more ...historyEntry) []historyEntry {
	entries=append(entries,more...)
	if len(entries)>historyLimit {entries=append([]historyEntry(nil),entries[len(entries)-historyLimit:]...)}
	return entries
}

func loadHistory(path string) ([]historyEntry,error) {
	if path=="" {return nil,nil}
	f,err:=os.Open(path)
	if os.IsNotExist(err) {return nil,nil}
	if err!=nil {return nil,err}
	defer f.Close()
	// Read only the last 256 KiB so even years of history don't delay launch.
	info,err:=f.Stat()
	if err!=nil {return nil,err}
	r:=bufio.NewReader(f)
	if info.Size()>256*1024 {
		if _,err=f.Seek(-256*1024,2);err!=nil {return nil,err}
		r.Reset(f)
		_,_=r.ReadString('\n') // skip partial first entry
	}
	s:=bufio.NewScanner(r)
	s.Buffer(make([]byte,4096),1024*1024)
	var entries []historyEntry
	for s.Scan(){
		var e historyEntry
		if json.Unmarshal(s.Bytes(),&e)==nil {entries=keepHistory(entries,e)}
	}
	return entries,s.Err()
}

func appendHistory(path string, entries []historyEntry) error {
	if path=="" || len(entries)==0 {return nil}
	if err:=os.MkdirAll(filepath.Dir(path),0700);err!=nil {return err}
	f,err:=os.OpenFile(path,os.O_CREATE|os.O_APPEND|os.O_WRONLY,0600)
	if err!=nil {return err}
	w:=bufio.NewWriter(f)
	enc:=json.NewEncoder(w)
	for _,e:=range entries {
		if err=enc.Encode(e);err!=nil {break}
	}
	if flushErr:=w.Flush();err==nil {err=flushErr}
	if closeErr:=f.Close();err==nil {err=closeErr}
	return err
}
