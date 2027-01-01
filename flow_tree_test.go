package main

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestConfiguredFlowHierarchy(t *testing.T) {
	catalog, err := discover([]byte(`{"controls":{
 "g":{"type":"Meter","name":"Rete","states":{"actual":"grid"}},
 "a":{"type":"Meter","name":"Ovest","states":{"actual":"a"},"details":{"actualFormat":"%.0fW"}},
 "b":{"type":"Meter","name":"Est","states":{"actual":"b"}},
 "c":{"type":"Meter","name":"Charging","states":{"actual":"c"}},
 "efm":{"type":"EFM","name":"Casa","states":{"Spwr":"unused","Ssoc":"unusedlevel","actual1":"main"},
 "details":{"rest":true,"nodes":[
 {"nodeType":"Grid","ctrlUuid":"g"},
 {"nodeType":"Group","title":"Tetto","nodes":[{"nodeType":"Production","ctrlUuid":"a"},{"nodeType":"Production","ctrlUuid":"b"}]},
 {"nodeType":"Load","title":"Abitazione","actualEfmState":"actual1","rest":true,"restName":"Altro","nodes":[
 {"nodeType":"Group","title":"Garage","nodes":[{"nodeType":"Load","title":"Wallbox","icon":"ElectricCar","ctrlUuid":"c"}]}]}
 ]}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if catalog["lox_efm_battery"].Kind != "" || catalog["lox_efm_soc"].Kind != "" {
		t.Fatal("unconfigured storage")
	}
	s := &session{states: map[string]float64{"grid": 1, "a": 1500, "b": 2.5, "main": 5, "c": 3, "unused": 0, "unusedlevel": 0}}
	var d dashboard
	d.attach(s, catalog)
	req := httptest.NewRequest("GET", "http://127.0.0.1:10091/energy/lox_efm_flow/values?tree=1", nil)
	req.RemoteAddr = "127.0.0.1:8765"
	w := httptest.NewRecorder()
	d.ServeHTTP(w, req)
	var view struct {
		Values map[string]float64
		Nodes  []liveNode
	}
	if json.Unmarshal(w.Body.Bytes(), &view) != nil || len(view.Nodes) != 3 || view.Values["pv"] != 4 || view.Values["home"] != 5 {
		t.Fatal(w.Body)
	}
	r := view.Nodes
	if r[0].Name != "Rete" || *r[1].Power != -4 || r[1].Children[0].Name != "Ovest" || *r[1].Children[0].Power != 1.5 {
		t.Fatal(w.Body)
	}
	children := r[2].Children
	if len(children) != 1 || children[0].Children[0].Name != "Wallbox" || children[0].Children[0].Icon != "ElectricCar" || *r[2].Power != 5 {
		t.Fatal(w.Body)
	}
	delete(s.states, "c")
	m := catalog["lox_efm_flow"].flow
	tree := m.liveTree(s, m.values(s))
	if len(tree[2].Children) != 1 || tree[2].Children[0].Power != nil || *tree[2].Power != 5 {
		t.Fatal(tree)
	}
}

func TestFlowMixedGroupAndNestedStorage(t *testing.T) {
	v := Control{Details: json.RawMessage(`{"nodes":[{"nodeType":"Group","title":"Mixed","nodes":[
 {"nodeType":"Load","actualEfmState":"load"},
 {"nodeType":"Production","actualEfmState":"pv"},
 {"nodeType":"Storage","ctrlUuid":"b"}
 ]}]}`)}
	m := newMonitor(v, map[string]Control{"b": {States: map[string]json.RawMessage{"actual": json.RawMessage(`"bat"`), "storage": json.RawMessage(`"pct"`)}}})
	s := &session{states: map[string]float64{"load": 2, "pv": 4, "bat": -1, "pct": 79}}
	values := m.values(s)
	tree := m.liveTree(s, values)
	if values["battery"] != 1 || values["pv"] != 4 || values["home"] != 2 || *tree[0].Power != -1 || *tree[0].Children[2].Level != 79 {
		t.Fatal(values, tree)
	}
}
