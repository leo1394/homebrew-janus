package approvalapi

import (
    "regexp"
    "strings"
)

func ValidPairInvite(line string,invite []byte)bool{
    if line=="RELY"{
        if strings.HasPrefix(string(invite),"J3|"){
            return len(invite)>=245&&len(invite)<=1024&&regexp.MustCompile("^J3[|][A-Za-z0-9.:/_|+=-]+$").Match(invite)&&strings.Count(string(invite),"|")==8
        }
        return len(invite)>=200&&len(invite)<=1024&&regexp.MustCompile("^J2[|][A-Za-z0-9.:/_|+=-]+$").Match(invite)&&strings.Count(string(invite),"|")==6
    }
    return regexp.MustCompile(`^janus://pair/[a-z0-9.-]{1,253}:[0-9]{1,5}/[0-9a-f]{64}/[A-Za-z0-9_-]{32}$`).Match(invite)
}

