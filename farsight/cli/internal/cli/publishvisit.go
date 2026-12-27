package cli

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"time"
)

// One visit to a published hostname, as a browser would make it, but at the
// address that the instance has reserved and not where DNS leads. So it says
// what the instance does, also before DNS is right.

// visitStage is how far a visit came.
type visitStage int

const (
	visitNobody    visitStage = iota // nobody took the connection
	visitEnded                       // it ended before a certificate came
	visitUntrusted                   // a certificate came that no browser accepts
	visitSilent                      // the certificate is right, and no answer came
	visitAnswered
)

// visited is what came of it.
type visited struct {
	stage  visitStage
	serial string    // the certificate's, in hex
	ends   time.Time // the certificate's
	status int       // of the answer
}

// visitWait is how long a visit may take.
const visitWait = 15 * time.Second

// visitDefault asks for the first page of a hostname at an address. A variable,
// so no test of the package goes out to the internet.
var visitDefault = func(ctx context.Context, hostname, address, serial string) visited {
	return visit(ctx, hostname, net.JoinHostPort(address, "443"), nil, serial)
}

// visit goes to at. roots are the authorities that it accepts, nil for those of
// this machine. Of the answer it reads the status alone.
//
// serial is a certificate from the test side, which no browser accepts, or "".
// When that very one comes, the visit goes on with it, if it is for this
// hostname and has not ended.
func visit(ctx context.Context, hostname, at string, roots *x509.CertPool, serial string) visited {
	ctx, stop := context.WithTimeout(ctx, visitWait)
	defer stop()
	conn, err := new(net.Dialer).DialContext(ctx, "tcp", at)
	if err != nil {
		return visited{stage: visitNobody}
	}
	defer func() { _ = conn.Close() }()
	if end, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(end)
	}

	line := tls.Client(conn, &tls.Config{ServerName: hostname, RootCAs: roots, MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}})
	if err := line.HandshakeContext(ctx); err != nil {
		var refused *tls.CertificateVerificationError
		if errors.As(err, &refused) && len(refused.UnverifiedCertificates) > 0 {
			came := refused.UnverifiedCertificates[0]
			if serial == "" || came.SerialNumber.Text(16) != serial {
				return withCertificate(visitUntrusted, came)
			}
			alone := x509.NewCertPool()
			alone.AddCert(came)
			return visit(ctx, hostname, at, alone, "")
		}
		return visited{stage: visitEnded}
	}
	v := withCertificate(visitSilent, line.ConnectionState().PeerCertificates[0])
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+hostname+"/", nil)
	if err != nil {
		return v
	}
	r.Close = true
	if err := r.Write(line); err != nil {
		return v
	}
	answer, err := http.ReadResponse(bufio.NewReader(line), r)
	if err != nil {
		return v
	}
	_ = answer.Body.Close()
	v.stage, v.status = visitAnswered, answer.StatusCode
	return v
}

func withCertificate(stage visitStage, c *x509.Certificate) visited {
	return visited{stage: stage, serial: c.SerialNumber.Text(16), ends: c.NotAfter}
}
