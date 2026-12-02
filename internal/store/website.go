package store

import (
    "errors"
    "net"
    "net/url"
    "strconv"
    "strings"
)

// WebsiteOrigin accepts explicit HTTP(S) destinations. IDN callers must
// supply ASCII punycode; browser and native approval display the same host.
func WebsiteOrigin(raw string)(string,string,int,error){
    u,err:=url.Parse(raw)
    if err!=nil||(u.Scheme!="https"&&u.Scheme!="http")||u.Host==""||u.User!=nil||u.Opaque!=""||strings.ContainsAny(raw,"\r\n\t\x00\\"){return "","",0,errors.New("website requires an HTTP or HTTPS URL without embedded credentials")}
    host:=strings.ToLower(u.Hostname());if host==""||len(host)>253||strings.HasSuffix(host,".")||strings.HasSuffix(u.Host,":"){return "","",0,errors.New("invalid website host")}
    for _,c:=range host{if c>127||!(c>='a'&&c<='z'||c>='0'&&c<='9'||c=='.'||c=='-'||c==':'){return "","",0,errors.New("website host must be an ASCII hostname or IP address")}}
    if net.ParseIP(host)==nil{if strings.Contains(host,":"){return "","",0,errors.New("invalid website IP address")};for _,part:=range strings.Split(host,"."){if part==""||len(part)>63||strings.HasPrefix(part,"-")||strings.HasSuffix(part,"-"){return "","",0,errors.New("invalid website hostname")}}}
    defaultPort:=443;if u.Scheme=="http"{defaultPort=80};port:=defaultPort;if u.Port()!=""{port,err=strconv.Atoi(u.Port());if err!=nil||port<1||port>65535{return "","",0,errors.New("invalid website port")}}
    authority:=host;if strings.Contains(host,":"){authority="["+host+"]"};if port!=defaultPort{authority=net.JoinHostPort(host,strconv.Itoa(port))}
    return u.Scheme+"://"+authority,host,port,nil
}
// WebsiteLoginURL preserves the entry path, excluding transient query/fragment data.
func WebsiteLoginURL(raw string)(string,error){
    origin,_,_,err:=WebsiteOrigin(raw);if err!=nil{return "",err}
    u,err:=url.Parse(raw);if err!=nil{return "",err}
    return origin+u.EscapedPath(),nil
}
// WebsiteDomain accepts an exact host with an optional explicit port, never a URL.
func WebsiteDomain(domain string)(string,error){
    if domain==""||strings.ContainsAny(domain,"/?#@\\\r\n\t "){return "",errors.New("website domain must be an exact hostname with an optional port")}
    origin,_,_,err:=WebsiteOrigin("https://"+domain);return origin,err
}
func validWebsiteUser(user string)bool{
    if strings.TrimSpace(user)==""||len(user)>254{return false}
    for _,c:=range user{if c<32||c==127{return false}};return true
}
func(s Store)PrepareWebsiteAccount(raw,user,name string)(Account,error){
    origin,host,port,err:=WebsiteOrigin(raw);if err!=nil{return Account{},err}
    loginURL,err:=WebsiteLoginURL(raw);if err!=nil{return Account{},err}
    if name==""{name=user+"@"+host}
    id,err:=newAccountID();if err!=nil{return Account{},err}
    a:=Account{ID:id,CredentialID:initialCredentialID(id),Name:name,Provider:"website",User:user,Host:host,Port:port,Revision:1,LoginURL:loginURL,WebsiteOrigin:origin,WebsiteState:"unverified"}
    if err:=validateAccounts(document{Accounts:[]Account{a}});err!=nil{return Account{},err};return a,nil
}
func(s Store)RegisterWebsiteAccount(a Account)error{
    if a.Provider!="website"{return errors.New("invalid website account")}
    unlock,err:=s.Lock("registry");if err!=nil{return err};defer unlock()
    doc,err:=s.readDocument();if err!=nil{return err}
    for _,row:=range doc.Accounts{if row.Provider=="website"&&row.WebsiteOrigin==a.WebsiteOrigin&&row.User==a.User{return errors.New("website account already exists")}}
    doc.Accounts=append(doc.Accounts,a);return s.saveDocument(doc)
}
