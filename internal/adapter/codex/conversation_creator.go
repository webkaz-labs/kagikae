package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// ConversationCreator is the login that Codex recorded as the one a conversation began
// under. The zero value is a conversation that has none. Its IDs never leave this
// package.
type ConversationCreator struct{ user, workspace string }

// LoginIdentity is whose a ChatGPT login is. Its IDs never leave this package.
type LoginIdentity struct{ user, workspace string }

// ReadLoginIdentity reads it from an auth.json, also from one whose tokens another program
// supplies (RunLoginCopy). ok is false for one that is no ChatGPT login, mixes two or does
// not name both the user and the workspace.
func ReadLoginIdentity(payload []byte) (identity LoginIdentity, ok bool) {
	tokens, ok := loginTokens(payload, authModeChatGPT, authModeExternal)
	if !ok || prefersOtherLogin(payload) {
		return LoginIdentity{}, false
	}
	owner, ok := tokens.owner()
	return LoginIdentity{user: owner.user, workspace: owner.workspace}, ok && owner.user != "" && owner.workspace != ""
}

// prefersOtherLogin reports whether Codex uses another login of payload than its tokens
// because no auth_mode names one (AuthDotJson::resolved_mode, 0.179.0).
func prefersOtherLogin(payload []byte) bool {
	var doc struct {
		AuthMode      *string        `json:"auth_mode"`
		PersonalToken jsontext.Value `json:"personal_access_token"`
		BedrockKey    jsontext.Value `json:"bedrock_api_key"`
		BedrockKeys   jsontext.Value `json:"bedrock_access_keys"`
		APIKey        jsontext.Value `json:"OPENAI_API_KEY"`
	}
	if json.Unmarshal(payload, &doc) != nil {
		return true
	}
	return doc.AuthMode == nil && slices.ContainsFunc([]jsontext.Value{doc.PersonalToken, doc.BedrockKey, doc.BedrockKeys, doc.APIKey},
		func(login jsontext.Value) bool { return len(login) > 0 && login.Kind() != 'n' })
}

// StartedBy reports whether the conversation began under login. Both IDs have to be
// there and equal: one workspace has several users, and one user several workspaces.
func (c ConversationCreator) StartedBy(login LoginIdentity) bool {
	return c.user != "" && c.workspace != "" && c.user == login.user && c.workspace == login.workspace
}

// DiffersFrom reports whether a Codex that checks the account does not let login resume
// the conversation (thread_resume_account.rs, 0.179.0): one of the IDs it recorded is
// not that of login.
func (c ConversationCreator) DiffersFrom(login LoginIdentity) bool {
	return c.user != "" && c.user != login.user || c.workspace != "" && c.workspace != login.workspace
}

// ReadConversationCreator reads it from the first line of the file of the conversation id
// that Codex recorded at path, which can be compressed since. It opens no file with
// another name.
func ReadConversationCreator(path, id string) (ConversationCreator, error) {
	if thread, ok := RolloutThread(filepath.Base(path)); !ok || thread != id {
		return ConversationCreator{}, fs.ErrInvalid
	}
	file, err := openConversation(path)
	if err != nil {
		return ConversationCreator{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return ConversationCreator{}, err
	}
	var content io.Reader = file
	if strings.HasSuffix(file.Name(), compressedConversation) {
		if content, err = decompressConversation(file, info.Size()); err != nil {
			return ConversationCreator{}, err
		}
	}
	line, err := bufio.NewReader(io.LimitReader(content, sessionHead+1)).ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return ConversationCreator{}, err
	}
	return sessionCreator(line), nil
}

// compressedConversation is what the name of a conversation file ends with once Codex
// compressed it.
const compressedConversation = ".zst"

// ConversationExists reports whether the file that Codex recorded at path is there,
// compressed or not.
func ConversationExists(path string) bool {
	file, err := openConversation(path)
	if err != nil {
		return false
	}
	_ = file.Close()
	return true
}

func openConversation(path string) (*os.File, error) {
	other := path + compressedConversation
	if plain, ok := strings.CutSuffix(path, compressedConversation); ok {
		other = plain
	}
	file, err := openRegular(path)
	if errors.Is(err, fs.ErrNotExist) {
		return openRegular(other)
	}
	return file, err
}

// openRegular opens a file without waiting for the writer of a FIFO.
func openRegular(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, errors.Join(fs.ErrInvalid, err)
	}
	return file, nil
}

// sessionCreator is the creator in the first line of a conversation, its session_meta.
// Another or a longer line names none.
func sessionCreator(line []byte) ConversationCreator {
	line = bytes.TrimRight(line, "\r\n")
	var doc struct {
		Type    string `json:"type"`
		Payload struct {
			CreatorUserID    string `json:"creator_user_id"`
			CreatorAccountID string `json:"creator_account_id"`
		} `json:"payload"`
	}
	if len(line) > sessionHead || json.Unmarshal(line, &doc) != nil || doc.Type != "session_meta" {
		return ConversationCreator{}
	}
	return ConversationCreator{user: doc.Payload.CreatorUserID, workspace: doc.Payload.CreatorAccountID}
}

func (c ConversationCreator) residentAccount() *adapter.ResidentAccount {
	account, ok := adapter.NewResidentAccount(c.workspace)
	if !ok {
		return nil
	}
	return &account
}

const (
	// resumeAccountCheck is the feature with which Codex refuses to resume a
	// conversation of another account. It is under development and off in 0.179.0.
	resumeAccountCheck = "cli_resume_account_check"
	// resumeCheckTimeout outlasts the 20 seconds that Codex gives the policies of a
	// managed workspace, which it reads for the answer: a Codex that renews its login
	// meanwhile is not to be killed.
	resumeCheckTimeout = 30 * time.Second
)

// ChecksResumeAccount reports whether binary, run in dir with env, would refuse to
// resume a conversation of another account. Any answer but a clear yes is no.
func ChecksResumeAccount(ctx context.Context, binary, dir string, env []string) bool {
	ctx, cancel := context.WithTimeout(ctx, resumeCheckTimeout)
	defer cancel()
	out, _, code := runner.RunWithEnv(ctx, runner.Request{Name: binary, Args: []string{"features", "list"}, Dir: dir, Env: runner.Environ(env...)})
	if code != 0 {
		return false
	}
	for line := range strings.Lines(out) {
		if fields := strings.Fields(line); len(fields) > 2 && fields[0] == resumeAccountCheck {
			return fields[len(fields)-1] == "true"
		}
	}
	return false
}
