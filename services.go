package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const serviceLimit=128

func supportedProbe(port int) bool {
	switch port {
	case 21,22,25,80,110,143,443,587,8000,8008,8080,8443,8888:
		return true
	}
	return false
}

func greetingService(line string) string {
	line=strings.ToUpper(strings.TrimSpace(line))
	switch {
	case strings.HasPrefix(line,"SSH-"):return "SSH banner"
	case strings.HasPrefix(line,"220") && strings.Contains(line,"SMTP"):return "SMTP greeting"
	case strings.HasPrefix(line,"220") && strings.Contains(line,"FTP"):return "FTP greeting"
	case strings.HasPrefix(line,"220"):return "220 greeting (ambiguous)"
	case strings.HasPrefix(line,"+OK"):return "POP3-like greeting"
	case strings.HasPrefix(line,"* OK"):return "IMAP-like greeting"
	}
	return ""
}

func serviceProbe(parent context.Context,r result) string {
	ctx,cancel:=context.WithTimeout(parent,1200*time.Millisecond);defer cancel()
	var d net.Dialer
	c,err:=d.DialContext(ctx,"tcp",net.JoinHostPort(r.IP,strconv.Itoa(r.Port)))
	if err!=nil {return ""}
	defer c.Close()
	if deadline,ok:=ctx.Deadline();ok {_=c.SetDeadline(deadline)}
	observed:=""
	switch r.Port {
	case 443,8443:
		// Only identify protocol negotiation; no credentials or trust assertion.
		t:=tls.Client(c,&tls.Config{InsecureSkipVerify:true,MinVersion:tls.VersionTLS12,ServerName:r.IP})
		if err:=t.HandshakeContext(ctx);err!=nil {return ""}
		c=t
		observed="TLS handshake"
		fallthrough
	case 80,8000,8008,8080,8888:
		host:=net.JoinHostPort(r.IP,strconv.Itoa(r.Port))
		req,err:=http.NewRequestWithContext(ctx,"HEAD","http://"+host+"/",nil)
		if err!=nil {return observed}
		req.Close=true
		req.Header.Set("User-Agent","NetScout/"+version)
		if err=req.Write(c);err!=nil {return observed}
		resp,err:=http.ReadResponse(bufio.NewReader(io.LimitReader(c,8192)),req)
		if err!=nil {return observed}
		resp.Body.Close()
		if observed!="" {return fmt.Sprintf("HTTPS %d",resp.StatusCode)}
		return fmt.Sprintf("HTTP %d",resp.StatusCode)
	default:
		line,_:=bufio.NewReader(io.LimitReader(c,512)).ReadString('\n')
		return greetingService(line)
	}
}

func identifyOpenServices(ctx context.Context, results []result) int {
	var indices []int
	// Prefer conventional protocol ports, then read passive greetings on other open ports.
	for _,known:=range []bool{true,false} {
		for i,r:=range results {
			if len(indices)>=serviceLimit {break}
			if r.Status=="open" && supportedProbe(r.Port)==known {indices=append(indices,i)}
		}
	}
	jobs:=make(chan int)
	var wg sync.WaitGroup
	for i:=0;i<8;i++ {
		wg.Add(1)
		go func(){defer wg.Done();for idx:=range jobs {results[idx].ObservedService=serviceProbe(ctx,results[idx])}}()
	}
	attempts:=0
loop:
	for _,i:=range indices {
		select {case jobs<-i:attempts++;case <-ctx.Done():break loop}
	}
	close(jobs);wg.Wait()
	return attempts
}
