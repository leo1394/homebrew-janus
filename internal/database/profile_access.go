package database

import (
    "context"
    "regexp"
    "strings"
)

// Access describes observed grants, never the authorization for a Janus operation.
// Only these locally defined labels can enter a profile. Grant text can contain
// account names, role names and, on older servers, authentication material.
type Access struct {
    Mode string `json:"mode"`
    Operations []string `json:"operations,omitempty"`
    SchemaOperations []string `json:"schemaOperations,omitempty"`
    Limited bool `json:"limited"`
    ServerReadOnly string `json:"serverReadOnly"`
}

var profileOperations=[]string{"SELECT","INSERT","UPDATE","DELETE","CREATE","ALTER","DROP","INDEX","CREATE VIEW","TRIGGER"}
const accessSettings="SHOW GLOBAL VARIABLES WHERE Variable_name IN ('read_only','super_read_only','partial_revokes','lower_case_table_names')"

type profileQuery func(string)(Result,error)

func(s *Sessions)profileAccess(ctx context.Context,id,database,table string)Access{
    return observeAccess(func(q string)(Result,error){return s.Query(ctx,id,q)},database,table)
}

func observeAccess(query profileQuery,database,table string)Access{
    access:=Access{Mode:"unknown",ServerReadOnly:"unknown"}
    settings:=map[string]string{}
    if result,err:=query(accessSettings);err==nil{
        for _,row:=range result.Rows{
            if len(row)==2&&row[0]!=nil&&row[1]!=nil{settings[strings.ToLower(*row[0])]=strings.ToUpper(*row[1])}
        }
        switch settings["read_only"]{case "ON","1":access.ServerReadOnly="on";case "OFF","0":access.ServerReadOnly="off"}
        if settings["super_read_only"]=="ON"||settings["super_read_only"]=="1"{access.ServerReadOnly="super"}
    }
    grants,err:=query("SHOW GRANTS")
    if err!=nil{return access}
    // Plain SHOW GRANTS includes role assignments but not their privileges.
    // Expand only currently active roles, never all assigned roles.
    for _,row:=range grants.Rows{
        if len(row)!=1||row[0]==nil{return access}
        if !roleGrant.MatchString(*row[0]){continue}
        roles,err:=query("SELECT CURRENT_ROLE()")
        if err!=nil||len(roles.Rows)!=1||len(roles.Rows[0])!=1||roles.Rows[0][0]==nil{return access}
        active:=*roles.Rows[0][0]
        if active=="NONE"{break}
        names:=strings.Split(active,",")
        if len(names)>64{return access}
        for i,name:=range names{
            // Rebuild each identifier from a restricted alphabet. Never execute
            // the original server-provided string or accept SQL expressions.
            match:=activeRole.FindStringSubmatch(strings.TrimSpace(name))
            if match==nil{return access}
            names[i]="'"+match[1]+"'@'"+match[2]+"'"
        }
        grants,err=query("SHOW GRANTS FOR CURRENT_USER USING "+strings.Join(names,","))
        if err!=nil{return access}
        break
    }
    return summarizeGrants(access,grants,database,table,settings)
}

const quotedName="`(?:[^`]|``)+`"
const grantName="("+quotedName+"|[a-zA-Z0-9_$%-]+|[*])"
var grantLine=regexp.MustCompile("^(GRANT|REVOKE) ([A-Z0-9_ ,]+) ON (?:TABLE )?"+grantName+"[.]"+grantName+" (?:TO|FROM) .+")
var grantColumns=regexp.MustCompile("[(](?:"+quotedName+"|[a-zA-Z0-9_$ ,])+[)]")
var roleGrant=regexp.MustCompile("^GRANT (?:`[^`]+`|'[^']+'|[a-zA-Z0-9_.-]+)@")
var activeRole=regexp.MustCompile("^`([a-zA-Z0-9_.-]{1,64})`@`([a-zA-Z0-9_.:%-]{1,255})`$")

func grantIdentifier(value string)string{
    if strings.HasPrefix(value,"`"){return strings.ReplaceAll(value[1:len(value)-1],"``","`")}
    return value
}

func summarizeGrants(access Access,grants Result,database,table string,settings map[string]string)Access{
    global,local,revoked:=map[string]bool{},map[string]bool{},map[string]bool{}
    limited,seen:=false,false
    for _,row:=range grants.Rows{
        if len(row)!=1||row[0]==nil{return access}
        line:=*row[0]
        if roleGrant.MatchString(line)||strings.HasPrefix(line,"GRANT PROXY ON "){continue}
        // Strip column lists only from the privilege part, not from object names.
        before,after,ok:=strings.Cut(line," ON ")
        if !ok{return access}
        if strings.HasPrefix(after,"FUNCTION ")||strings.HasPrefix(after,"PROCEDURE "){continue}
        privileges:=grantColumns.ReplaceAllString(before,"")
        m:=grantLine.FindStringSubmatch(privileges+" ON "+after)
        if m==nil{return access}
        seen=true
        db,tbl:=grantIdentifier(m[3]),grantIdentifier(m[4])
        if database!=""&&m[3]!="*"{
            if m[4]=="*"&&settings["partial_revokes"]!="ON"&&strings.ContainsAny(db,"%_\\"){
                matches,certain:=schemaGrantMatches(db,database,settings)
                if !certain{return access}
                if !matches{continue}
            }else if !sameGrantName(db,database,settings){continue}
        }
        if table!=""&&m[4]!="*"&&!sameGrantName(tbl,table,settings){continue}
        ops:=map[string]bool{}
        for _,part:=range strings.Split(m[2],","){
            name:=strings.TrimSpace(part)
            if name=="ALL PRIVILEGES"||name=="ALL"{for _,op:=range profileOperations{ops[op]=true}}else{ops[name]=true}
        }
        for _,op:=range profileOperations{
            if !ops[op]{continue}
            switch{
            case m[1]=="REVOKE":
                if database==""{limited=true}else{revoked[op]=true}
            case m[3]=="*":
                global[op]=true
            default:
                local[op]=true
                if database==""||table==""&&m[4]!="*"||privileges!=before{limited=true}
            }
        }
    }
    if !seen{return access}
    access.Limited=limited
    read,write:=false,false
    for _,op:=range profileOperations{
        if !local[op]&&(!global[op]||revoked[op]){continue}
        switch op{
        case "SELECT":read=true
        case "INSERT","UPDATE","DELETE":write=true
        default:access.SchemaOperations=append(access.SchemaOperations,op);continue
        }
        access.Operations=append(access.Operations,op)
    }
    switch{case read&&write:access.Mode="read-write";case read:access.Mode="read-only";case write:access.Mode="write-only";default:access.Mode="none"}
    return access
}

// Schema grants can use SQL wildcards. Overlapping patterns are order-dependent,
// so do not claim a result when a non-literal pattern could affect this schema.
func schemaGrantMatches(pattern,name string,settings map[string]string)(bool,bool){
    if len(pattern)>256{return false,false}
    var literal,expression strings.Builder
    wildcard,escape:=false,false
    for _,r:=range pattern{
        switch{
        case !escape&&r=='\\':escape=true;continue
        case !escape&&r=='%':wildcard=true;expression.WriteString(".*")
        case !escape&&r=='_':wildcard=true;expression.WriteString(".")
        default:literal.WriteRune(r);expression.WriteString(regexp.QuoteMeta(string(r)))
        }
        escape=false
    }
    if escape{return false,false}
    if !wildcard{return sameGrantName(literal.String(),name,settings),true}
    if sameGrantName(pattern,name,settings){return true,true}
    possible,err:=regexp.MatchString("(?is)^"+expression.String()+"$",name)
    return false,err==nil&&!possible
}

func sameGrantName(a,b string,settings map[string]string)bool{
    return a==b||(settings["lower_case_table_names"]=="1"||settings["lower_case_table_names"]=="2")&&strings.EqualFold(a,b)
}
