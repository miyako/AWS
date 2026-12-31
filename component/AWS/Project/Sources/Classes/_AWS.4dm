// Shared by every service class: builds the request, runs the CLI, decodes the reply.
property _cli : cs._CLI
property profile : Text
property region : Text

Class constructor($target : Text; $options : Object)
	This._cli:=cs._CLI.new("awskit"; $target)
	This.profile:=""
	This.region:=""
	If ($options#Null)
		If (Value type($options.profile)=Is text)
			This.profile:=$options.profile
		End if
		If (Value type($options.region)=Is text)
			This.region:=$options.region
		End if
	End if

Function _call($group : Text; $operation : Text; $params : Object; $seconds : Integer)->$result : Object
	var $request : Object
	var $key : Text
	$request:={}
	If (This.profile#"")
		$request.profile:=This.profile
	End if
	If (This.region#"")
		$request.region:=This.region
	End if
	If ($params#Null)
		For each ($key; OB Keys($params))
			$request[$key]:=$params[$key]
		End for each
	End if
	If ($seconds<=0)
		$seconds:=25
	End if
	$request.timeoutSeconds:=$seconds
	// The CLI gives up first and reports "timeout"; 4D's kill is only the backstop.
	$result:=This._cli.execute(New collection($group; $operation); {input: JSON Stringify($request); timeout: $seconds+10})
	$result:=This._decode($result)

// Copies optional settings onto a request without letting them replace required fields.
Function _merge($request : Object; $options : Object)->$merged : Object
	var $key : Text
	$merged:=$request
	If ($options#Null)
		For each ($key; OB Keys($options))
			If (Not(OB Is defined($merged; $key)))
				$merged[$key]:=$options[$key]
			End if
		End for each
	End if

// File/Folder (including /RESOURCES or /DATA virtual paths) to a native absolute path.
Function _path($value : Variant)->$path : Text
	Case of
		: (Value type($value)=Is text)
			$path:=$value
		: (Value type($value)#Is object)
			$path:=""
		: (Is Windows)
			$path:=$value.platformPath
		: (OB Instance of($value; 4D.File))
			$path:=File($value.platformPath; fk platform path).path
		: (OB Instance of($value; 4D.Folder))
			$path:=Folder($value.platformPath; fk platform path).path
	End case

Function _decode($result : Object)->$decoded : Object
	var $payload : Variant
	var $stream : Text
	var $previous : Text
	var $parseErrors : Collection
	var CLI_LastErrors : Collection
	var $failed : Boolean
	$decoded:=$result
	$failed:=Not($result.ok)
	If ($failed)
		If ($result.error.code#"cli_error")
			return $result
		End if
		$stream:=$result.stderr
	Else
		$stream:=$result.stdout
	End if
	$previous:=Method called on error(ek local)
	CLI_LastErrors:=Null
	ON ERR CALL("_CaptureError"; ek local)
	$payload:=JSON Parse($stream)
	If ($previous="")
		ON ERR CALL(""; ek local)
	Else
		ON ERR CALL($previous; ek local)
	End if
	$parseErrors:=CLI_LastErrors
	CLI_LastErrors:=Null
	If (($parseErrors#Null) | (Value type($payload)#Is object))
		$decoded.ok:=False
		$decoded.error:={code: "invalid_protocol"; message: "CLI response must be a JSON object"}
		return
	End if
	If ((Value type($payload.protocol)#Is real) & (Value type($payload.protocol)#Is longint))
		$decoded.ok:=False
		$decoded.error:={code: "invalid_protocol"; message: "Unsupported CLI protocol version"}
		return
	End if
	If ($payload.protocol#1)
		$decoded.ok:=False
		$decoded.error:={code: "invalid_protocol"; message: "Unsupported CLI protocol version"}
		return
	End if
	If ($failed)
		If (Value type($payload.error)=Is object)
			$decoded.error:=$payload.error
			return
		End if
	Else
		If (OB Is defined($payload; "result"))
			$decoded.value:=$payload.result
			return
		End if
		If (OB Is defined($payload; "version"))
			$decoded.value:=$payload
			return
		End if
	End if
	$decoded.ok:=False
	$decoded.error:={code: "invalid_protocol"; message: "Unexpected CLI response"}

Function version()->$result : Object
	$result:=This._cli.execute(New collection("--version"))
	$result:=This._decode($result)

Function capabilities()->$result : Object
	$result:=This._cli.execute(New collection("ops"))
	$result:=This._decode($result)
