Class extends _AWS

Class constructor($target : Text; $options : Object)
	Super($target; $options)

Function roles($options : Object)->$result : Object
	$result:=This._call("iam"; "list-roles"; $options; 25)

Function createRole($name : Text; $trustPolicy : Object)->$result : Object
	$result:=This._call("iam"; "create-role"; {name: $name; trustPolicy: $trustPolicy}; 25)

Function putRolePolicy($roleName : Text; $policyName : Text; $policy : Object)->$result : Object
	$result:=This._call("iam"; "put-role-policy"; {roleName: $roleName; policyName: $policyName; policy: $policy}; 25)
