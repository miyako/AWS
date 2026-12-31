Class extends _AWS

Class constructor($target : Text; $options : Object)
	Super($target; $options)

Function request($domain : Text; $alternativeNames : Collection)->$result : Object
	var $params : Object
	$params:={domain: $domain}
	If ($alternativeNames#Null)
		$params.alternativeNames:=$alternativeNames
	End if
	$result:=This._call("cert"; "request"; $params; 25)

Function status($arn : Text)->$result : Object
	$result:=This._call("cert"; "status"; {arn: $arn}; 25)

Function validateDNS($arn : Text; $hostedZoneId : Text)->$result : Object
	$result:=This._call("cert"; "validate-dns"; {arn: $arn; hostedZoneId: $hostedZoneId}; 25)
