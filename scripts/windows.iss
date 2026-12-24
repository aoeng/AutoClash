[Setup]
AppId=AutoClash.Client.Windows
AppName=AutoClash
SetupIconFile=..\apps\client\windows\runner\resources\app_icon.ico
AppVersion={#Version}
VersionInfoVersion={#Version}.{#Build}
AppVerName=AutoClash {#Version} ({#Build})
AppMutex=AutoClash.Client.Windows
DefaultDirName={localappdata}\Programs\AutoClash
DefaultGroupName=AutoClash
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir={#Output}
OutputBaseFilename=AutoClash-{#Version}-{#Build}-windows-x64
UninstallDisplayIcon={app}\autoclash.exe
Compression=lzma2/normal
SolidCompression=yes
WizardStyle=modern
DisableProgramGroupPage=yes
CloseApplications=no
RestartApplications=no
SetupLogging=no

[Languages]
Name: "zhcn"; MessagesFile: "{#Chinese}"
Name: "en"; MessagesFile: "compiler:Default.isl"

[Files]
Source: "{#Release}\autoclash.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Release}\autoclash-proxy.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Release}\flutter_windows.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Release}\data\*"; DestDir: "{app}\data"; Flags: ignoreversion recursesubdirs createallsubdirs
; Flutter may omit the top-level native asset manifest in clean builds.
Source: "{#Release}\native_assets.json"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist
Source: "{#Release}\source-catalog.json"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Release}\install-tun-service.ps1"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Release}\mihomo.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Release}\wintun.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Release}\Wintun-LICENSE.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Notices}\*"; DestDir: "{app}\licenses"; Flags: ignoreversion
Source: "{#CRT}\msvcp140.dll"; DestDir: "{app}"
Source: "{#CRT}\vcruntime140.dll"; DestDir: "{app}"
Source: "{#CRT}\vcruntime140_1.dll"; DestDir: "{app}"

[Icons]
Name: "{userprograms}\AutoClash"; Filename: "{app}\autoclash.exe"; WorkingDir: "{app}"
Name: "{userdesktop}\AutoClash"; Filename: "{app}\autoclash.exe"; WorkingDir: "{app}"; Tasks: desktopicon

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; Flags: unchecked

[Run]
Filename: "{app}\autoclash.exe"; WorkingDir: "{app}"; Description: "{cm:LaunchProgram,AutoClash}"; Flags: postinstall nowait skipifsilent

[Code]
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  Key, Command: String;
begin
  if CurUninstallStep = usUninstall then begin
    Key := 'Software\Microsoft\Windows\CurrentVersion\Run';
    if RegQueryStringValue(HKCU, Key, 'AutoClash', Command) and
       (CompareText(Command, ExpandConstant('"{app}\autoclash.exe" --autostart')) = 0) then
      RegDeleteValue(HKCU, Key, 'AutoClash');
  end;
end;
