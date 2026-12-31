Class extends _AWS

Class constructor($target : Text; $options : Object)
	Super($target; $options)

Function buckets()->$result : Object
	$result:=This._call("s3"; "list-buckets"; Null; 25)

Function createBucket($bucket : Text)->$result : Object
	$result:=This._call("s3"; "create-bucket"; {bucket: $bucket}; 25)

Function objects($bucket : Text; $options : Object)->$result : Object
	$result:=This._call("s3"; "list"; This._merge({bucket: $bucket}; $options); 25)

// $source : 4D.File, 4D.Folder or absolute path
Function upload($bucket : Text; $source : Variant; $options : Object)->$result : Object
	$result:=This._call("s3"; "upload"; This._merge({bucket: $bucket; source: This._path($source)}; $options); 3600)

Function download($bucket : Text; $key : Text; $destination : Variant; $options : Object)->$result : Object
	$result:=This._call("s3"; "download"; This._merge({bucket: $bucket; key: $key; destination: This._path($destination)}; $options); 3600)

Function presign($bucket : Text; $key : Text; $expiresSeconds : Integer)->$result : Object
	$result:=This._call("s3"; "presign"; {bucket: $bucket; key: $key; expiresSeconds: $expiresSeconds}; 25)
