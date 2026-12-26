package main

type scanProfile struct {
	name,ports,interval,workers,timeout string
	identify bool
}

var profiles=[]scanProfile{
	{"quick","22,80,443,445,3389,5432,8080","15s","16","750ms",false},
	{"standard",defaultPorts,"15s","16","750ms",false},
	{"detailed",defaultPorts+",88,111,135,389,465,587,636,993,995,1433,1521,2049,2375,27017,5000,5900,6443,8008,8888,9000,9090","45s","16","1s",true},
}

func findProfile(name string) (scanProfile,bool) {
	for _,p:=range profiles {if p.name==name {return p,true}}
	return scanProfile{},false
}
