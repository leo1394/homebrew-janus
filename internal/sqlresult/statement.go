package sqlresult

func StatementComplete(s string,sqlite bool)bool{
    var quote byte;line,block:=false,false;last:=byte(0)
    for i:=0;i<len(s);i++{c:=s[i]
        if line{if c=='\n'{line=false};continue};if block{if c=='*'&&i+1<len(s)&&s[i+1]=='/'{block=false;i++};continue}
        if quote!=0{if !sqlite&&c=='\\'{i++;continue};if c==quote{if i+1<len(s)&&s[i+1]==quote{i++}else{quote=0}};continue}
        if sqlite&&c=='['{quote=']';last=c;continue};if !sqlite&&c=='#'{line=true;continue};if c=='-'&&i+1<len(s)&&s[i+1]=='-'&&(sqlite||i+2<len(s)&&s[i+2]<=' '){line=true;i++;continue};if c=='/'&&i+1<len(s)&&s[i+1]=='*'{block=true;i++;continue}
        if c=='\''||c=='"'||c=='`'{quote=c;last=c;continue};if c>' '{last=c}
    };return quote==0&&!block&&last==';'
}
