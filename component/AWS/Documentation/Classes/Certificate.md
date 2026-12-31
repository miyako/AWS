# Certificate

`cs.AWSKit.Certificate.new(target; {profile; region})`

ACM, default region us-east-1: `request(domain; {names})`, `status(arn)`, `validateDNS(arn; hostedZoneId)`.

Every method returns `{ok; value}` or `{ok: False; error: {code; message}}`.
