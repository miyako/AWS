Class extends _AWS

Class constructor($target : Text; $options : Object)
	Super($target; $options)

// IAM Identity Center. Start, show the URL, then poll: no 4D process is held for minutes.
Function loginStart()->$result : Object
	$result:=This._call("sso"; "login-start"; Null; 25)

Function loginPoll($handle : Text)->$result : Object
	$result:=This._call("sso"; "login-poll"; {handle: $handle}; 25)

// Convenience for desktop use. Blocks, so call it outside the UI process.
Function login($seconds : Integer)->$result : Object
	var $started : Object
	var $deadline; $wait : Integer
	$started:=This.loginStart()
	If (Not($started.ok))
		return $started
	End if
	OPEN URL($started.value.verificationUriComplete)
	If ($seconds<=0)
		$seconds:=180
	End if
	$deadline:=Tickcount+($seconds*60)
	$wait:=$started.value.interval
	Repeat
		DELAY PROCESS(Current process; $wait*60)
		$result:=This.loginPoll($started.value.handle)
		If (Not($result.ok))
			return
		End if
		Case of
			: ($result.value.status="authorized")
				return
			: ($result.value.status="slow_down")
				$wait+=5
		End case
	Until (Tickcount>$deadline)
	$result:={ok: False; error: {code: "timeout"; message: "Login was not approved in time"}}

Function logout()->$result : Object
	$result:=This._call("sso"; "logout"; Null; 25)

Function whoami()->$result : Object
	$result:=This._call("sts"; "whoami"; Null; 25)
