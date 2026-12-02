package store

import ("testing"; "os")

func TestWebsiteOriginBoundaries(t *testing.T){
    for _,raw:=range []string{"ftp://example.com","https://u:p@example.com","https://example.com.","https://example.com:","https://[foo:bar]","https://例子.com","https://example.com:0","https://example.com:65536","https://bad_host","https://example.com\\evil"}{if _,_,_,err:=WebsiteOrigin(raw);err==nil{t.Errorf("accepted %q",raw)}}
    for raw,want:=range map[string]string{"https://EXAMPLE.com:443/login":"https://example.com","https://example.com:8443/login":"https://example.com:8443","https://[::1]/":"https://[::1]"}{got,_,_,err:=WebsiteOrigin(raw);if err!=nil||got!=want{t.Errorf("origin %q: %s %v",raw,got,err)}}
}
func TestWebsiteAccountRoundTripAndIsolation(t *testing.T){
    root:=t.TempDir();if err:=os.Chmod(root,0700);err!=nil{t.Fatal(err)};s:=Store{Root:root};a,err:=s.PrepareWebsiteAccount("https://example.com/login","alice@example.com","Example");if err!=nil{t.Fatal(err)}
    if err=s.RegisterWebsiteAccount(a);err!=nil{t.Fatal(err)};saved,err:=s.Account(a.ID);if err!=nil||saved!=a{t.Fatal("round trip failed")}
    if err=s.RegisterWebsiteAccount(a);err==nil{t.Fatal("duplicate accepted")}
    next:=a;next.Revision++;next.WebsiteOrigin="https://evil.example";if s.ReplaceAccount(a,next)==nil{t.Fatal("origin mutation accepted")}
    if next,err:=s.PrepareWebsiteAccount("https://example.com/login?redirect=other&token=x#secret","alice","Other");err!=nil||next.LoginURL!="https://example.com/login"{t.Fatal("login path was not preserved or transient details retained")}
    if rows,err:=s.List();err!=nil||len(rows)!=0{t.Fatal("website became a device")}
}

func TestWebsiteDomainStrictMatching(t *testing.T){
    for _,bad:=range []string{"", "https://example.com", "example.com/login", "example.com?redirect=x", "*.example.com", "user@example.com", "example.com#token", " example.com"}{if _,err:=WebsiteDomain(bad);err==nil{t.Fatalf("accepted domain %q",bad)}}
    for raw,want:=range map[string]string{"EXAMPLE.com":"https://example.com","login.example.com":"https://login.example.com","example.com:8443":"https://example.com:8443"}{got,err:=WebsiteDomain(raw);if err!=nil||got!=want{t.Fatalf("domain %s: %s %v",raw,got,err)}}
    s:=Store{Root:t.TempDir()};os.Chmod(s.Root,0700)
    a,err:=s.PrepareWebsiteAccount("https://example.com/login?state=one","alice","");if err!=nil{t.Fatal(err)}
    if err=s.RegisterWebsiteAccount(a);err!=nil{t.Fatal(err)}
    b,err:=s.PrepareWebsiteAccount("https://example.com/sso?state=two","alice","Other");if err!=nil{t.Fatal(err)}
    if s.RegisterWebsiteAccount(b)==nil{t.Fatal("dynamic SSO URL created a duplicate account")}
    legacy:=a;legacy.LoginURL="https://example.com/login?state=old#token";doc:=document{Accounts:[]Account{legacy}};normalizeAccounts(&doc)
    if doc.Accounts[0]!=a{t.Fatal("normalization changed identity or retained URL details")}
}

func TestWebsiteHTTPEntryPathAndProtocolIsolation(t *testing.T){
    s:=Store{Root:t.TempDir()};os.Chmod(s.Root,0700)
    a,err:=s.PrepareWebsiteAccount("http://www.xcai1618.com/backend?state=x#token","synthetic","");if err!=nil{t.Fatal(err)}
    if a.LoginURL!="http://www.xcai1618.com/backend"||a.WebsiteOrigin!="http://www.xcai1618.com"||a.Port!=80{t.Fatal("wrong HTTP binding")}
    if err=s.RegisterWebsiteAccount(a);err!=nil{t.Fatal(err)}
    saved,err:=s.Account(a.ID);if err!=nil||saved!=a{t.Fatal("entry path lost after reload",err)}
    b,err:=s.PrepareWebsiteAccount("https://www.xcai1618.com/backend","synthetic","HTTPS account");if err!=nil{t.Fatal(err)}
    if b.WebsiteOrigin==a.WebsiteOrigin||b.Port!=443{t.Fatal("protocol boundaries merged")}
    if err=s.RegisterWebsiteAccount(b);err!=nil{t.Fatal(err)}
    for raw,want:=range map[string]string{"http://EXAMPLE.com:80/backend":"http://example.com/backend","http://example.com:8080/a%2Fb":"http://example.com:8080/a%2Fb","https://pan.baidu.com/":"https://pan.baidu.com/"}{got,err:=WebsiteLoginURL(raw);if err!=nil||got!=want{t.Fatal(raw,got,err)}}
}
