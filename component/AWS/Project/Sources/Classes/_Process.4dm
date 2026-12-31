Function quote($argument : Text)->$quoted : Text
	var $i; $slashes; $j : Integer
	var $character : Text
	$quoted:="\""
	$slashes:=0
	For ($i; 1; Length($argument))
		$character:=Substring($argument; $i; 1)
		If (Is Windows)
			Case of
				: ($character="\\")
					$slashes+=1
				: ($character="\"")
					For ($j; 1; (2*$slashes)+1)
						$quoted+="\\"
					End for
					$quoted+="\""
					$slashes:=0
				Else
					For ($j; 1; $slashes)
						$quoted+="\\"
					End for
					$quoted+=$character
					$slashes:=0
			End case
		Else
			If (($character="\\") | ($character="\""))
				$quoted+="\\"
			End if
			$quoted+=$character
		End if
	End for
	For ($j; 1; 2*$slashes)
		$quoted+="\\"
	End for
	$quoted+="\""

Function execute($file : 4D.File; $arguments : Collection; $settings : Object)->$result : Object
	var $command; $argument : Text
	var $value : Variant
	var $options : Object
	var $previous : Text
	var $launchErrors : Collection
	var CLI_LastErrors : Collection
	var $worker : 4D.SystemWorker
	var $paused; $timeout : Integer
	var $input : Blob
	If (($file=Null) | ($arguments=Null))
		return New object("ok"; False; "error"; New object("code"; "invalid_argument"; "message"; "Executable File and arguments Collection are required"))
	End if
	$command:=This.quote($file.path)
	For each ($value; $arguments)
		If ((Value type($value)#Is text) & (Value type($value)#Is object))
			return New object("ok"; False; "error"; New object("code"; "invalid_argument"; "message"; "Arguments must be Text, File or Folder"))
		End if
		Case of
			: (Value type($value)=Is text)
				$argument:=$value
			: (OB Instance of($value; 4D.File))
				$argument:=File($value.platformPath; fk platform path).path
				If (Is Windows)
					$argument:=$value.platformPath
				End if
			: (OB Instance of($value; 4D.Folder))
				$argument:=Folder($value.platformPath; fk platform path).path
				If (Is Windows)
					$argument:=$value.platformPath
				End if
			Else
				return New object("ok"; False; "error"; New object("code"; "invalid_argument"; "message"; "Arguments must be Text, File or Folder"))
		End case
		If (Position(Char(0); $argument; *)>0)
			return New object("ok"; False; "error"; New object("code"; "invalid_argument"; "message"; "NUL is not permitted in process arguments"))
		End if
		$command+=" "+This.quote($argument)
	End for each
	$timeout:=30
	If ($settings#Null)
		If ((Value type($settings.timeout)=Is real) | (Value type($settings.timeout)=Is longint))
			$timeout:=$settings.timeout
		End if
	End if
	$options:=New object("dataType"; "text"; "encoding"; "UTF-8"; "hideWindow"; True; "timeout"; $timeout; "currentDirectory"; $file.parent)
	$previous:=Method called on error(ek local)
	CLI_LastErrors:=Null
	ON ERR CALL("_CaptureError"; ek local)
	$worker:=4D.SystemWorker.new($command; $options)
	If ($previous="")
		ON ERR CALL(""; ek local)
	Else
		ON ERR CALL($previous; ek local)
	End if
	$launchErrors:=CLI_LastErrors
	CLI_LastErrors:=Null
	If ($worker=Null)
		return New object("ok"; False; "error"; New object("code"; "launch_failed"; "message"; "4D could not create the system worker"; "details"; $launchErrors))
	End if
	// stdin carries parameters and secrets, so they never appear in the process list.
	// Posting a Blob fixes the encoding to UTF-8.
	If ($settings#Null)
		If (Value type($settings.input)=Is text)
			CONVERT FROM TEXT($settings.input; "UTF-8"; $input)
			$worker.postMessage($input)
		End if
	End if
	$worker.closeInput()
	$worker.wait()
	// The engine can publish a worker's termination status just after wait()
	// returns for a process that exits immediately after its last write. Re-read
	// the status for a bounded time so a successful run is not reported as
	// process_terminated; a really killed or timed-out process keeps a Null
	// exit code and still fails the checks below.
	$paused:=0
	While (($worker.exitCode=Null) & ($paused<20))
		DELAY PROCESS(Current process; 6)
		$paused:=$paused+1
	End while
	$result:=New object("ok"; False; "stdout"; $worker.response; "stderr"; $worker.responseError; "exitCode"; $worker.exitCode)
	Case of
		: ($worker.errors#Null)
			$result.error:=New object("code"; "process_error"; "message"; "System worker execution failed"; "details"; $worker.errors)
		: ($worker.exitCode=Null)
			$result.error:=New object("code"; "process_terminated"; "message"; "Process did not exit normally (including timeout)")
		: ($worker.exitCode#0)
			$result.error:=New object("code"; "cli_error"; "message"; $worker.responseError)
		Else
			$result.ok:=True
	End case
