Class extends _AWS

Class constructor($target : Text; $options : Object)
	Super($target; $options)

// $options : {aliases; certificateArn; defaultRootObject}
Function create($bucket : Text; $options : Object)->$result : Object
	$result:=This._call("cdn"; "create"; This._merge({bucket: $bucket}; $options); 90)

// Repairs a create() that stopped before the bucket policy was written.
Function allowBucket($id : Text; $bucket : Text)->$result : Object
	$result:=This._call("cdn"; "allow-bucket"; {id: $id; bucket: $bucket}; 25)

Function status($id : Text)->$result : Object
	$result:=This._call("cdn"; "status"; {id: $id}; 25)

Function invalidate($id : Text; $paths : Collection)->$result : Object
	var $params : Object
	$params:={id: $id}
	If ($paths#Null)
		$params.paths:=$paths
	End if
	$result:=This._call("cdn"; "invalidate"; $params; 25)

Function pointDomain($id : Text; $domain : Text; $hostedZoneId : Text)->$result : Object
	$result:=This._call("cdn"; "dns"; {id: $id; domain: $domain; hostedZoneId: $hostedZoneId}; 25)
