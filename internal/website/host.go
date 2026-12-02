package website

import (
    "bytes"
    "context"
    "crypto/rand"
    "encoding/binary"
    "encoding/hex"
    "encoding/json"
    "errors"
    "io"
    "sync"
    "time"

    "github.com/leo1394/homebrew-janus/internal/store"
    "github.com/leo1394/homebrew-janus/internal/database"
)

const ProtocolVersion=1
const MaxMessage=64<<10

type Target struct {
    Origin string `json:"origin"`
    TabID int `json:"tabId"`
    WindowID int `json:"windowId"`
    DocumentID string `json:"documentId"`
    FrameID int `json:"frameId"`
}
type Params struct {
    AccountID string `json:"accountId,omitempty"`
    Target Target `json:"target,omitempty"`
    Permit string `json:"permit,omitempty"`
    SessionID string `json:"sessionId,omitempty"`
    Status string `json:"status,omitempty"`
    Candidate bool `json:"candidate,omitempty"`
}
type Request struct { Version int `json:"version"`; ID string `json:"requestId"`; Method string `json:"method"`; Params Params `json:"params"` }
type Response struct { Version int `json:"version"`; ID string `json:"requestId"`; Result any `json:"result,omitempty"`; Error string `json:"error,omitempty"` }
type lease struct {
    Info database.SessionInfo
    Account store.Account
    Target Target
    Secret []byte
    Permit string
    Deadline time.Time
    Delivered bool
    Candidate bool
    Cancel context.CancelFunc
}
type Host struct {
    Store store.Store
    Browser string
    Namespace string
    Idle time.Duration
    Password func(context.Context,store.Account,string,string,bool)([]byte,error)
    Confirm func(context.Context,store.Account,string)error
    Registered func()bool
    Now func()time.Time
    auditMu sync.Mutex
    auditID string
    mu sync.Mutex
    leases map[string]*lease
}
func(h *Host)Init()error{
    if h.Browser!="Chrome"&&h.Browser!="Edge"{return errors.New("unsupported browser")}
    if h.Idle==0{h.Idle=15*time.Minute};if h.Idle<5*time.Minute||h.Idle>time.Hour{return errors.New("idle timeout must be 5m to 1h")}
    if h.Password==nil{h.Password=database.WebsitePassword};if h.Now==nil{h.Now=time.Now}
    h.leases=map[string]*lease{};return nil
}
func token()string{var b [24]byte;if _,err:=rand.Read(b[:]);err!=nil{panic("system random unavailable")};return hex.EncodeToString(b[:])}
func wipe(b []byte){for i:=range b{b[i]=0}}
func validateTarget(t Target)error{
    origin,_,_,err:=store.WebsiteOrigin(t.Origin)
    if err!=nil||origin!=t.Origin||t.TabID<0||t.WindowID<0||t.FrameID!=0||len(t.DocumentID)<1||len(t.DocumentID)>128{return errors.New("invalid or unsupported browser target")}
    for _,c:=range t.DocumentID{if c<33||c>126{return errors.New("invalid document identity")}};return nil
}
func(h *Host)expireLocked(){
    if h.Registered!=nil&&!h.Registered(){for id:=range h.leases{h.removeLocked(id)};return}
    now:=h.Now();for id,l:=range h.leases{
        a,err:=h.Store.Account(l.Account.ID)
        if err!=nil||a!=l.Account||now.Sub(l.Info.LastUsed)>=h.Idle{h.removeLocked(id);continue}
        if len(l.Secret)>0&&!now.Before(l.Deadline){wipe(l.Secret);l.Secret=nil;l.Permit="";l.Info.State="expired"}
    }
}
func(h *Host)removeLocked(id string){if l:=h.leases[id];l!=nil{if l.Cancel!=nil{l.Cancel()};wipe(l.Secret);_ = h.audit("authorization-ended",l.Account.ID,id);delete(h.leases,id)}}
func(h *Host)Close(){h.mu.Lock();defer h.mu.Unlock();for id:=range h.leases{h.removeLocked(id)}}
func(h *Host)List()[]database.SessionInfo{h.mu.Lock();defer h.mu.Unlock();h.expireLocked();out:=[]database.SessionInfo{};for _,l:=range h.leases{out=append(out,l.Info)};return out}
func(h *Host)Revoke(id string)error{h.mu.Lock();defer h.mu.Unlock();if h.leases[id]==nil{return errors.New("unknown website authorization")};h.removeLocked(id);return nil}
func(h *Host)Handle(ctx context.Context,q Request)(any,error){
    if q.Version!=ProtocolVersion||q.ID==""||len(q.ID)>128{return nil,errors.New("unsupported browser protocol")}
    if h.Registered!=nil&&!h.Registered(){h.Close();return nil,errors.New("browser registration changed or removed")}
    p:=q.Params
    if q.Method=="hello"{return map[string]any{"version":1,"browser":h.Browser,"actions":[]string{"fill"},"automaticSubmit":false},nil}
    if q.Method=="account.listForOrigin"{
        if err:=validateTarget(p.Target);err!=nil{return nil,err};rows,err:=h.Store.Accounts();if err!=nil{return nil,err}
        accounts:=[]map[string]any{};for _,a:=range rows{if a.Provider=="website"&&a.WebsiteOrigin==p.Target.Origin{accounts=append(accounts,map[string]any{"id":a.ID,"name":a.Name,"username":a.User,"state":a.WebsiteState,"hasCandidate":a.CandidateCredentialID!=""})}};return map[string]any{"accounts":accounts},nil
    }
    if q.Method=="target.cancel"{
        if err:=validateTarget(p.Target);err!=nil{return nil,err};h.mu.Lock();defer h.mu.Unlock()
        for id,l:=range h.leases{if l.Target==p.Target&&l.Info.State!="filled"&&l.Info.State!="user-confirmed"{h.removeLocked(id)}};return map[string]any{},nil
    }
    if q.Method=="login.request"{
        if err:=validateTarget(p.Target);err!=nil{return nil,err};a,err:=h.Store.Account(p.AccountID);if err!=nil||a.Provider!="website"||a.WebsiteOrigin!=p.Target.Origin{return nil,errors.New("website account does not match target")}
        selected:=a;if p.Candidate{if a.CandidateCredentialID==""{return nil,errors.New("no candidate credential")};selected.CredentialID=a.CandidateCredentialID}
        approval,cancel:=context.WithCancel(ctx);defer cancel()
        id:=token();l:=&lease{Info:database.SessionInfo{ID:id,AccountID:a.ID,Provider:"website",State:"awaitingApproval",LastUsed:h.Now()},Account:a,Target:p.Target,Candidate:p.Candidate,Cancel:cancel}
        h.mu.Lock();h.expireLocked();if len(h.leases)>=16{h.mu.Unlock();return nil,errors.New("too many website requests")};h.leases[id]=l;h.mu.Unlock()
        if err:=h.audit("approval-requested",a.ID,id);err!=nil{h.Revoke(id);return nil,err}
        secret,err:=h.Password(approval,selected,h.Namespace,h.Browser,false)
        if err==nil&&(len(secret)==0||len(secret)>16384){err=errors.New("invalid credential length")}
        h.mu.Lock();defer h.mu.Unlock();h.expireLocked()
        if err!=nil||h.leases[id]!=l||approval.Err()!=nil{wipe(secret);h.removeLocked(id);return nil,errors.New("website approval canceled or unavailable")}
        l.Secret=secret;l.Permit=token();l.Deadline=h.Now().Add(30*time.Second);l.Info.State="approved";l.Info.LastUsed=h.Now();l.Cancel=nil
        return map[string]any{"sessionId":id,"permit":l.Permit,"expiresIn":30},nil
    }
    if q.Method=="lease.revoke"||q.Method=="login.cancel"{return map[string]any{},h.Revoke(p.SessionID)}
    h.mu.Lock();h.expireLocked();l:=h.leases[p.SessionID]
    if l==nil{h.mu.Unlock();return nil,errors.New("website authorization expired or revoked")}
    if q.Method=="login.status"{info:=l.Info;h.mu.Unlock();return info,nil}
    if q.Method=="fill.claim"{
        defer h.mu.Unlock()
        if l.Target!=p.Target||p.Permit==""||p.Permit!=l.Permit||!h.Now().Before(l.Deadline)||l.Delivered{return nil,errors.New("fill permission is invalid, consumed or expired")}
        if err:=h.audit("fill-delivery",l.Account.ID,l.Info.ID);err!=nil{return nil,err}
        l.Permit="";l.Delivered=true;l.Info.State="filling";l.Info.LastUsed=h.Now()
        secret:=string(l.Secret);wipe(l.Secret);l.Secret=nil
        return map[string]any{"username":l.Account.User,"password":secret},nil
    }
    if q.Method=="fill.result"{
        defer h.mu.Unlock()
        if l.Target!=p.Target||!l.Delivered||l.Info.State!="filling"||(p.Status!="filled"&&p.Status!="failed"){return nil,errors.New("invalid fill result")}
        if err:=h.audit("fill-"+p.Status,l.Account.ID,l.Info.ID);err!=nil{return nil,err}
        l.Info.State=p.Status;if p.Status=="filled"{l.Info.LastUsed=h.Now()};return map[string]any{"state":l.Info.State,"login":"unknown"},nil
    }
    if q.Method=="login.confirm"{
        if l.Target!=p.Target||l.Info.State!="filled"||h.Confirm==nil{h.mu.Unlock();return nil,errors.New("login confirmation unavailable")}
        a:=l.Account;h.mu.Unlock()
        if err:=h.Confirm(ctx,a,h.Namespace);err!=nil{return nil,errors.New("login confirmation canceled")}
        h.mu.Lock();defer h.mu.Unlock();h.expireLocked();if h.leases[p.SessionID]!=l{return nil,errors.New("authorization revoked during confirmation")}
        if err:=h.audit("user-confirmed",a.ID,l.Info.ID);err!=nil{return nil,err}
        next:=a;next.Revision++;next.WebsiteState="user-confirmed";if l.Candidate{next.CredentialID=a.CandidateCredentialID;next.CandidateCredentialID=""}
        if err:=h.Store.ReplaceAccount(a,next);err!=nil{return nil,err};l.Account=next;l.Info.State="user-confirmed";l.Info.LastUsed=h.Now();return map[string]any{"state":"user-confirmed","verifiedBy":"user"},nil
    }
    h.mu.Unlock();return nil,errors.New("unsupported browser method")
}
func ReadFrame(in io.Reader,q *Request)error{
    var length uint32;if err:=binary.Read(in,binary.LittleEndian,&length);err!=nil{return err};if length==0||length>MaxMessage{return errors.New("invalid browser message length")}
    b:=make([]byte,length);if _,err:=io.ReadFull(in,b);err!=nil{return err};defer wipe(b)
    d:=json.NewDecoder(bytes.NewReader(b));d.DisallowUnknownFields();if d.Decode(q)!=nil{return errors.New("invalid browser message")};var extra any;if d.Decode(&extra)!=io.EOF{return errors.New("invalid trailing browser message")};return nil
}
func WriteFrame(out io.Writer,r Response)error{b,err:=json.Marshal(r);if err!=nil{return err};defer wipe(b);if len(b)>MaxMessage{return errors.New("browser response too large")};if err:=binary.Write(out,binary.LittleEndian,uint32(len(b)));err!=nil{return err};_,err=out.Write(b);return err}
func(h *Host)Serve(ctx context.Context,in io.Reader,out io.Writer)error{
    ctx,cancel:=context.WithCancel(ctx)
    messages:=make(chan Request);failed:=make(chan error,1)
    go func(){defer cancel();for{var q Request;if err:=ReadFrame(in,&q);err!=nil{failed<-err;return};select{case messages<-q:case <-ctx.Done():return}}}()
    var writers sync.Mutex;var workers sync.WaitGroup;defer func(){cancel();h.Close();workers.Wait()}();slots:=make(chan struct{},8)
    ticker:=time.NewTicker(time.Second);defer ticker.Stop()
    for{select{
    case <-ctx.Done():return nil
    case <-ticker.C:h.mu.Lock();h.expireLocked();h.mu.Unlock()
    case q:=<-messages:
        select{case slots<-struct{}{}:default:return errors.New("too many pending browser operations")}
        workers.Add(1);go func(q Request){defer workers.Done();defer func(){<-slots}();result,err:=h.Handle(ctx,q);reply:=Response{Version:1,ID:q.ID,Result:result};if err!=nil{reply.Result=nil;reply.Error=err.Error()};writers.Lock();defer writers.Unlock();if WriteFrame(out,reply)!=nil{cancel()}}(q)
    }}
}
