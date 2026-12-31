# IAM

`cs.AWSKit.IAM.new(target; {profile; region})`

`roles({options})`, `createRole(name; trustPolicy)`, `putRolePolicy(role; name; policy)`.

Every method returns `{ok; value}` or `{ok: False; error: {code; message}}`.
