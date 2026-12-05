package wsd

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

const probe = `<?xml version="1.0" encoding="utf-8"?><soap:Envelope xmlns:soap="http://www.w3.org/2003/05/soap-envelope" xmlns:wsa="http://schemas.xmlsoap.org/ws/2004/08/addressing" xmlns:wsd="http://schemas.xmlsoap.org/ws/2005/04/discovery" xmlns:wsdp="http://schemas.xmlsoap.org/ws/2006/02/devprof"><soap:Header><wsa:To>urn:schemas-xmlsoap-org:ws:2005:04:discovery</wsa:To><wsa:Action>http://schemas.xmlsoap.org/ws/2005/04/discovery/%s</wsa:Action><wsa:MessageID>urn:uuid:%s</wsa:MessageID></soap:Header><soap:Body>%s</soap:Body></soap:Envelope>`

func TestTypesAndParse(t *testing.T) {
	for in, want := range map[string]bool{"": true, "wsdp:Device": true, "a:Computer b:X": true, "wprt:PrintDeviceType": false} {
		if typesMatch(in) != want {
			t.Errorf("typesMatch(%q)", in)
		}
	}
	if _, ok := parse([]byte("<x")); ok {
		t.Error("broken xml accepted")
	}
	if _, ok := parse([]byte(fmt.Sprintf(probe, "Probe", strings.Repeat("a", 300), ""))); ok {
		t.Error("long MessageID accepted")
	}
}

// TestResponder: Probe und Resolve per Unicast an die eigene Schnittstelle, Metadaten per HTTP
func TestResponder(t *testing.T) {
	ifs := localIfaces()
	if len(ifs) == 0 {
		t.Skip("no multicast interface")
	}
	r, err := Start(Config{Computer: "LABSRV", Workgroup: "LAB<&>", UDPPort: 37021, HTTPPort: 53571})
	if err != nil {
		t.Skip("start:", err)
	}
	defer r.Close()
	ip := r.ifs[0].ip
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ask := func(act, id, body string) string {
		c.WriteTo([]byte(fmt.Sprintf(probe, act, id, body)), &net.UDPAddr{IP: ip, Port: 37021})
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		b := make([]byte, maxMsg)
		n, _, err := c.ReadFrom(b)
		if err != nil {
			return ""
		}
		return string(b[:n])
	}
	out := ask("Probe", "p1", "<wsd:Probe><wsd:Types>wsdp:Device</wsd:Types></wsd:Probe>")
	if !strings.Contains(out, "ProbeMatches") || !strings.Contains(out, "<wsa:RelatesTo>urn:uuid:p1</wsa:RelatesTo>") || !strings.Contains(out, r.xaddr(ip)) {
		t.Fatalf("probe: %s", out)
	}
	out = ask("Resolve", "r1", "<wsd:Resolve><wsa:EndpointReference><wsa:Address>urn:uuid:"+r.uuid+"</wsa:Address></wsa:EndpointReference></wsd:Resolve>")
	if !strings.Contains(out, "ResolveMatches") {
		t.Fatalf("resolve: %s", out)
	}
	if out := ask("Probe", "p2", "<wsd:Probe><wsd:Types>wprt:PrintDeviceType</wsd:Types></wsd:Probe>"); out != "" {
		t.Fatalf("printer probe answered: %s", out)
	}
	get := `<soap:Envelope xmlns:soap="http://www.w3.org/2003/05/soap-envelope" xmlns:wsa="http://schemas.xmlsoap.org/ws/2004/08/addressing"><soap:Header><wsa:Action>http://schemas.xmlsoap.org/ws/2004/09/transfer/Get</wsa:Action><wsa:MessageID>urn:uuid:g1</wsa:MessageID></soap:Header><soap:Body/></soap:Envelope>`
	resp, err := http.Post(r.xaddr(ip), "application/soap+xml", strings.NewReader(get))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(b), "<pub:Computer>LABSRV/Workgroup:LAB&lt;&amp;&gt;</pub:Computer>") {
		t.Fatalf("get: %d %s", resp.StatusCode, b)
	}
	if resp, err := http.Get(r.xaddr(ip)); err == nil {
		if resp.StatusCode != 404 {
			t.Fatalf("GET method: %d", resp.StatusCode)
		}
		resp.Body.Close()
	}
}
