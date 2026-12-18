package sessionserve

import (
    "testing"
    "time"
)

func TestPostgresLease(t *testing.T){
    h:=databaseHarness(t,&fakeBackend{},time.Minute,"postgresql")
    for _,s:=range []scope{{Database:"bad\nname"},{Access:"write"},{ReadAccess:"all-accessible-databases"},{Schema:"pg_catalog"},{Operations:[]string{"sql.alter"}},{Operations:[]string{"sql.insert"}}}{
        if s.Database==""{s.Database="test"}
        h.send(t,"session.request",leaseRequest{Resource:h.p.ID,Scope:s})
        if h.read(t)["error"]!="invalid_scope"{t.Fatal("invalid scope accepted")}
    }
    h.send(t,"session.request",leaseRequest{Resource:h.p.ID,Scope:scope{Database:"test",Access:"read",Schema:"reports"}})
    reply:=h.read(t);id,ok:=reply["sessionID"].(string);if !ok||reply["adapter"]!="postgresql"{t.Fatal("unable to open")}
    grant:=reply["scope"].(map[string]any)
    if grant["readAccess"]!="current-database"||grant["database"]!="test"||grant["schema"]!="reports"{t.Fatal("incorrect grant")}
    for _,e:=range []execution{{Session:id,Operation:"sql.insert"},{Session:id,Operation:"sql.query",SQL:"SELECT * FROM public.orders"},{Session:"other",Operation:"sql.query",SQL:"SELECT 1"}}{
        h.send(t,"session.execute",e);if h.read(t)["error"]==nil{t.Fatal("scope not enforced")}
    }
    h.send(t,"session.execute",execution{Session:id,Operation:"sql.query",SQL:"SELECT * FROM reports.orders WHERE id=$1",Args:[]any{1}})
    if h.read(t)["error"]!=nil||h.b.calls.Load()!=1{t.Fatal("read failed")}
    h.send(t,"session.revoke",map[string]string{"sessionID":id});if h.read(t)["revoked"]!=true{t.Fatal("revoke failed")};h.ended(t)
    expired:=databaseHarness(t,&fakeBackend{},20*time.Millisecond,"postgresql");expired.open(t);expired.ended(t)
}
