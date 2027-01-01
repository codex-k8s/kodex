package integration

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/codex-k8s/kodex/libs/go/sshcompose"
	"golang.org/x/crypto/ssh"
)

// SSHComposeRenewal obtains only a freshly committed permit for the same protected deployment.
// SSHComposeRenewal получает лишь fresh committed permit того же защищённого deployment.
type SSHComposeRenewal func(context.Context) ([]byte, error)

// RunSSHCompose performs the fixed forced command over an exact literal host and full host-key pin.
// RunSSHCompose выполняет fixed forced command через exact literal host и полный host-key pin.
func RunSSHCompose(ctx context.Context, target sshcompose.Target, key, permitJSON []byte, bundle *sshcompose.Bundle, renew SSHComposeRenewal) (sshcompose.Response, error) {
	return RunAdmittedSSHCompose(ctx, sshcompose.Admission{}, target, key, permitJSON, bundle, renew)
}

// RunAdmittedSSHCompose checks the immutable operator binding again immediately before transport setup.
// RunAdmittedSSHCompose повторно сверяет неизменяемую привязку оператора непосредственно перед подключением.
func RunAdmittedSSHCompose(ctx context.Context, admission sshcompose.Admission, target sshcompose.Target, key, permitJSON []byte, bundle *sshcompose.Bundle, renew SSHComposeRenewal) (sshcompose.Response, error) {
	return runSSHCompose(ctx, admission, target, key, permitJSON, bundle, renew, (&net.Dialer{Timeout: 5 * time.Second}).DialContext)
}

// runSSHCompose keeps the production exact-address protocol while permitting an isolated loopback transport fixture.
// runSSHCompose сохраняет production exact-address протокол и позволяет изолированную loopback transport fixture.
func runSSHCompose(ctx context.Context, admission sshcompose.Admission, target sshcompose.Target, key, permitJSON []byte, bundle *sshcompose.Bundle, renew SSHComposeRenewal, dial func(context.Context, string, string) (net.Conn, error), streams ...applicationSSHStream) (sshcompose.Response, error) {
	if dial == nil || admission.ValidateTarget(target) != nil || len(key) == 0 || len(key) > 16384 {
		return sshcompose.Response{}, sshcompose.ErrorInvalid
	}
	var permit sshcompose.SignedPermit
	if sshcompose.Decode(permitJSON, &permit, 16384) != nil {
		return sshcompose.Response{}, sshcompose.ErrorInvalid
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return sshcompose.Response{}, sshcompose.ErrorInvalid
	}
	public, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(target.HostKey))
	if err != nil || len(rest) != 0 || public.Type() != ssh.KeyAlgoED25519 {
		return sshcompose.Response{}, sshcompose.ErrorInvalid
	}
	address := net.JoinHostPort(target.Address, strconv.Itoa(target.Port))
	config := &ssh.ClientConfig{User: target.User, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, Timeout: 5 * time.Second, HostKeyAlgorithms: []string{ssh.KeyAlgoED25519},
		HostKeyCallback: func(hostname string, remote net.Addr, presented ssh.PublicKey) error {
			if hostname != address || remote.String() != address || subtle.ConstantTimeCompare(public.Marshal(), presented.Marshal()) != 1 {
				return sshcompose.ErrorInvalid
			}
			return nil
		}}
	connection, err := dial(ctx, "tcp", address)
	if err != nil {
		return sshcompose.Response{}, sshcompose.ErrorInvalid
	}
	defer connection.Close()
	closed := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { _ = connection.Close(); close(closed) })
	defer func() {
		if !stop() {
			<-closed
		}
	}()
	if connection.SetDeadline(time.Now().Add(5*time.Second)) != nil {
		return sshcompose.Response{}, sshcompose.ErrorInvalid
	}
	secure, channels, requests, err := ssh.NewClientConn(connection, address, config)
	if err != nil {
		return sshcompose.Response{}, sshcompose.ErrorInvalid
	}
	client := ssh.NewClient(secure, channels, requests)
	defer client.Close()
	if connection.SetDeadline(time.Time{}) != nil {
		return sshcompose.Response{}, sshcompose.ErrorInvalid
	}
	session, err := client.NewSession()
	if err != nil {
		return sshcompose.Response{}, sshcompose.ErrorInvalid
	}
	defer session.Close()
	input, err := session.StdinPipe()
	if err != nil {
		return sshcompose.Response{}, sshcompose.ErrorInvalid
	}
	defer input.Close()
	output, err := session.StdoutPipe()
	if err != nil {
		return sshcompose.Response{}, sshcompose.ErrorInvalid
	}
	session.Stderr = io.Discard
	if len(streams) > 1 || len(streams) == 1 && (bundle != nil || target.Protocol() != sshcompose.ApplicationProtocol || streams[0].open == nil || renew == nil || streams[0].deployment.Validate() != nil) {
		return sshcompose.Response{}, sshcompose.ErrorInvalid
	}
	if session.Start(target.SSHCommand()) != nil {
		return sshcompose.Response{}, sshcompose.ErrorInvalid
	}
	var writeMu sync.Mutex
	send := func(frame sshcompose.Request) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return json.NewEncoder(input).Encode(frame)
	}
	if send(sshcompose.Request{Permit: permit, Bundle: bundle}) != nil {
		return sshcompose.Response{}, &UnknownOutcomeError{}
	}
	renewContext, cancelRenew := context.WithCancel(ctx)
	defer cancelRenew()
	renewDone := make(chan struct{})
	go func() {
		defer close(renewDone)
		if renew == nil {
			return
		}
		ticker := time.NewTicker(8 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-renewContext.Done():
				return
			case <-ticker.C:
				bounded, cancel := context.WithTimeout(renewContext, 3*time.Second)
				raw, err := renew(bounded)
				cancel()
				var signed sshcompose.SignedPermit
				if err != nil || sshcompose.Decode(raw, &signed, 16384) != nil || send(sshcompose.Request{Permit: signed}) != nil {
					_ = connection.Close()
					return
				}
			}
		}
	}()
	streamDone := make(chan error, 1)
	if len(streams) == 1 {
		go func() {
			writer := &applicationFrameWriter{ctx: renewContext, send: send}
			err := sshcompose.StreamApplication(renewContext, streams[0].deployment, streams[0].open, writer)
			if err == nil {
				err = send(sshcompose.Request{Chunk: &sshcompose.ApplicationChunk{Offset: writer.offset, End: true}})
			}
			if err != nil {
				_ = connection.Close()
			}
			streamDone <- err
		}()
	} else {
		streamDone <- nil
	}
	raw, readErr := io.ReadAll(io.LimitReader(output, 16385))
	cancelRenew()
	if writeMu.TryLock() {
		_ = input.Close()
		writeMu.Unlock()
	} else {
		_ = connection.Close()
	}
	if readErr != nil || len(raw) > 16384 {
		_ = connection.Close()
	}
	<-renewDone
	if streamErr := <-streamDone; streamErr != nil || readErr != nil || session.Wait() != nil || ctx.Err() != nil {
		return sshcompose.Response{}, &UnknownOutcomeError{}
	}
	var response sshcompose.Response
	if sshcompose.Decode(bytes.TrimSpace(raw), &response, 16384) != nil || response.Version != target.Protocol() || response.TargetRef != target.Ref || !response.Ready {
		return sshcompose.Response{}, &UnknownOutcomeError{}
	}
	return response, nil
}

// applicationSSHStream pairs one authorized blob source with the admission selected by the owner.
// applicationSSHStream связывает разрешённый источник объектов с выбранным владельцем допуском.
type applicationSSHStream struct {
	deployment sshcompose.ApplicationDeployment
	open       sshcompose.ApplicationBlobReader
}

// RunApplicationSSH confines image transfer to SSHv2 deploys with an active renewal path.
// RunApplicationSSH разрешает передачу образа только для выкладки SSHv2 с действующим продлением.
func RunApplicationSSH(ctx context.Context, admission sshcompose.Admission, target sshcompose.Target, key, permit []byte, renew SSHComposeRenewal, app sshcompose.ApplicationDeployment, open sshcompose.ApplicationBlobReader) (sshcompose.Response, error) {
	return runSSHCompose(ctx, admission, target, key, permit, nil, renew, (&net.Dialer{Timeout: 5 * time.Second}).DialContext, applicationSSHStream{deployment: app, open: open})
}

// applicationFrameWriter bounds each independent frame and checks cancellation before committing its bytes.
// applicationFrameWriter ограничивает каждый кадр и проверяет отмену до отправки его байтов.
type applicationFrameWriter struct {
	ctx    context.Context
	send   func(sshcompose.Request) error
	offset int64
}

// Write serializes contiguous fragments while allowing a renewal between any two frames.
// Write последовательно отправляет фрагменты с возможностью продления между соседними кадрами.
func (w *applicationFrameWriter) Write(raw []byte) (int, error) {
	n := 0
	for len(raw) > 0 {
		size := min(len(raw), sshcompose.ApplicationChunkSize)
		if w.ctx.Err() != nil || w.offset+int64(size) > sshcompose.MaximumApplicationBytes {
			return n, sshcompose.ErrorInvalid
		}
		if err := w.send(sshcompose.Request{Chunk: &sshcompose.ApplicationChunk{Offset: w.offset, Data: raw[:size]}}); err != nil {
			return n, err
		}
		n += size
		w.offset += int64(size)
		raw = raw[size:]
	}
	return n, nil
}
