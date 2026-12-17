package constants

// AppLogin is the state of an account's ChatGPT app login in kae app list.
type AppLogin string

const (
	// AppLoginCopy: kae's copy of the saved login, without its refresh token.
	AppLoginCopy AppLogin = "copy"
	// AppLoginOwn: the app signed in by itself, or its file is not one kae wrote.
	AppLoginOwn AppLogin = "own_login"
	// AppLoginMissing: no login file; the app was signed out or never opened.
	AppLoginMissing AppLogin = "missing"
	// AppLoginExpired: kae's copy, whose access token has expired.
	AppLoginExpired AppLogin = "expired"
)

func (AppLogin) Tokens() []string {
	return Strings(AppLoginCopy, AppLoginOwn, AppLoginMissing, AppLoginExpired)
}

// AppLoginWrite is what kae app open did with the app's login.
type AppLoginWrite string

const (
	AppLoginCreated  AppLoginWrite = "created"
	AppLoginReplaced AppLoginWrite = "replaced"
	AppLoginKept     AppLoginWrite = "kept"
)

func (AppLoginWrite) Tokens() []string {
	return Strings(AppLoginCreated, AppLoginReplaced, AppLoginKept)
}

// AppConfigWrite is what kae app open did with the app's config.toml.
type AppConfigWrite string

const (
	// AppConfigCopied: the app's first copy of the user's settings.
	AppConfigCopied AppConfigWrite = "copied"
	// AppConfigReplaced: a new copy, with the settings it had in config.toml.previous.
	AppConfigReplaced AppConfigWrite = "replaced"
	AppConfigKept     AppConfigWrite = "kept"
)

func (AppConfigWrite) Tokens() []string {
	return Strings(AppConfigCopied, AppConfigReplaced, AppConfigKept)
}
