Class extends _AWS

Class constructor($target : Text; $options : Object)
	Super($target; $options)

// $app : {domain; clientId {; port; scopes; identityProvider}}
// Opens the browser on the machine running this code (not for headless servers).
Function signIn($app : Object)->$result : Object
	$result:=This._call("cognito"; "sign-in"; $app; 180)

Function refresh($domain : Text; $clientId : Text; $refreshToken : Text)->$result : Object
	$result:=This._call("cognito"; "refresh"; {domain: $domain; clientId: $clientId; refreshToken: $refreshToken}; 25)

Function userPools()->$result : Object
	$result:=This._call("cognito"; "list-user-pools"; Null; 25)

Function createAppClient($userPoolId : Text; $name : Text; $callbackUrls : Collection; $options : Object)->$result : Object
	$result:=This._call("cognito"; "create-app-client"; This._merge({userPoolId: $userPoolId; name: $name; callbackUrls: $callbackUrls}; $options); 25)

// $provider : {name; type: "SAML"|"OIDC"; details: {...} {; attributeMapping: {...}}}
Function createIdentityProvider($userPoolId : Text; $provider : Object)->$result : Object
	$result:=This._call("cognito"; "create-identity-provider"; This._merge({userPoolId: $userPoolId}; $provider); 25)
