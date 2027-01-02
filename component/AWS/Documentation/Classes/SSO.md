# SSO

`cs.AWSKit.SSO.new(target; {profile; region})`

IAM Identity Center sign-in: `loginStart()`, `loginPoll(handle)`, `login({seconds})`, `logout()`, `whoami()`. The token cache in `~/.aws/sso/cache` is shared with AWS CLI v2.

Every method returns `{ok; value}` or `{ok: False; error: {code; message}}`.

`version()` runs `awskit --version`, whose output is `{"protocol":1,"version":"21.0.2"}`.
