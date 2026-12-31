# CDN

`cs.AWSKit.CDN.new(target; {profile; region})`

CloudFront over a private S3 bucket: `create(bucket; {options})`, `allowBucket(id; bucket)` (repairs a partial create), `status(id)`, `invalidate(id; {paths})`, `pointDomain(id; domain; hostedZoneId)`.

Every method returns `{ok; value}` or `{ok: False; error: {code; message}}`.
