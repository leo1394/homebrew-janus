package database

import (
    "crypto/sha256"
    "crypto/tls"
    "crypto/x509"
    "encoding/hex"
    "errors"
    "time"
)

// Only these results cross the owner pipe. Never send the peer's certificate,
// subject names, verification error text or the approved CA to the CLI.
type CertificateCheck uint8
const (
    CheckUnknown CertificateCheck=iota
    CheckPassed
    CheckFailed
    CheckExpired
    CheckNotYetValid
    CheckUntrusted
)
type CertificateChecks struct{
    Validity CertificateCheck
    Trust CertificateCheck
    Host CertificateCheck
    NoHostNames bool
}

func certificateFailure(target Target,err error)*ConnectionError{
    var verification *tls.CertificateVerificationError
    var unknownCA x509.UnknownAuthorityError;var hostname x509.HostnameError;var invalid x509.CertificateInvalidError
    var chain []*x509.Certificate
    checks:=&CertificateChecks{}
    switch{
    case errors.As(err,&verification):
        // Platform verifiers can return a non-typed cause inside this wrapper.
        chain=verification.UnverifiedCertificates
    case errors.As(err,&unknownCA):
        checks.Trust=CheckUntrusted
    case errors.As(err,&hostname):
        checks.Host=CheckFailed
    case errors.As(err,&invalid):
        checks.Trust=CheckFailed
    default:return nil
    }
    if len(chain)>0&&chain[0]!=nil{
        leaf:=chain[0]
        now:=time.Now()
        switch{
        case now.Before(leaf.NotBefore):checks.Validity=CheckNotYetValid
        case now.After(leaf.NotAfter):checks.Validity=CheckExpired
        default:checks.Validity=CheckPassed
        }
        checks.Host=CheckPassed
        if leaf.VerifyHostname(target.Host)!=nil{checks.Host=CheckFailed}
        checks.NoHostNames=len(leaf.DNSNames)==0&&len(leaf.IPAddresses)==0

        // Verification stops at the first error. Check the chain separately
        // without a hostname, using the same trust policy, for diagnostics only.
        if roots,e:=targetRoots(target);e==nil{
            intermediates:=x509.NewCertPool()
            for _,cert:=range chain[1:]{if cert!=nil{intermediates.AddCert(cert)}}
            _,e=leaf.Verify(x509.VerifyOptions{Roots:roots,Intermediates:intermediates,CurrentTime:now})
            switch{
            case e==nil:checks.Trust=CheckPassed
            case errors.As(e,&unknownCA):checks.Trust=CheckUntrusted
            default:checks.Trust=CheckFailed
            }
        }
    }
    failure:=&ConnectionError{Code:"tls_certificate",Certificate:checks,Target:target}
    if len(chain)>0&&eligibleLeaf(chain[0]){failure.fingerprint=certificateFingerprint(chain[0])}
    return failure
}

func certificateFingerprint(leaf *x509.Certificate)string{
    sum:=sha256.Sum256(leaf.Raw)
    return hex.EncodeToString(sum[:])
}

// An explicit pin replaces issuer and hostname trust only. The exact leaf
// must still be valid for server authentication on every physical connection.
func eligibleLeaf(leaf *x509.Certificate)bool{
    if leaf==nil||len(leaf.Raw)==0{return false}
    roots:=x509.NewCertPool();roots.AddCert(leaf)
    _,err:=leaf.Verify(x509.VerifyOptions{Roots:roots})
    return err==nil
}

func bindCertificate(config *tls.Config,pin string){
    // Go's default verification would reject a private or mismatched name
    // before the pin check. Never enable this path without a validated pin.
    config.VerifyConnection=func(state tls.ConnectionState)error{
        certs:=state.PeerCertificates
        if len(certs)==0||!eligibleLeaf(certs[0])||certificateFingerprint(certs[0])!=pin{
            return &tls.CertificateVerificationError{UnverifiedCertificates:certs,Err:errors.New("server certificate does not match the approved fingerprint or is no longer valid")}
        }
        return nil
    }
    config.InsecureSkipVerify=true
}
