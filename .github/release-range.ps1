param(
    [Parameter(Mandatory)]
    [ValidateSet('desktop', 'native')]
    [string] $Product
)

$ErrorActionPreference = 'Stop'
$prefix = if ($Product -eq 'native') { 'native-v' } else { 'v' }
$tags = git tag --merged 'HEAD^' --list "$prefix*" --sort=-version:refname
if ($LASTEXITCODE) { throw 'Cannot read release history' }
$previous = $tags | Where-Object { $_ -cmatch "^$prefix[0-9]+\.[0-9]+\.[0-9]+$" } | Select-Object -First 1
if ($previous) { "$previous..HEAD" }
