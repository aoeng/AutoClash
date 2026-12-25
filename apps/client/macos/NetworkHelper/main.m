// Standalone, session-scoped network helper. Never receives subscriptions,
// node credentials, URLs, shell commands, paths to executables or rules.
#import <Foundation/Foundation.h>
#import <SystemConfiguration/SystemConfiguration.h>
#import <arpa/inet.h>
#import <net/if.h>
#if __has_include(<net/if_utun.h>)
#import <net/if_utun.h>
#else
#define UTUN_CONTROL_NAME "com.apple.net.utun_control"
#define UTUN_OPT_IFNAME 2
#endif
#import <sys/kern_control.h>
#import <sys/sys_domain.h>
#import <sys/un.h>
#import <sys/file.h>
#import <sys/ioctl.h>
#import <poll.h>
#import <signal.h>
#import <unistd.h>

static SCDynamicStoreRef store;
static NSString *service, *uplink, *device, *key;
static NSDictionary *physicalNetwork;
static CFAbsoluteTime lastRouteCheck;
static NSDictionary *original, *applied;
static int tun = -1, lockFD = -1;
static BOOL active;
static volatile sig_atomic_t exiting;

static void terminate(int signal) { exiting = 1; }

static NSDictionary *value(NSString *path) {
  id object = CFBridgingRelease(SCDynamicStoreCopyValue(store, (__bridge CFStringRef)path));
  return [object isKindOfClass:NSDictionary.class] ? object : nil;
}

static NSDictionary *primary(void) {
  return value(@"State:/Network/Global/IPv4") ?: value(@"State:/Network/Global/IPv6");
}

static NSDictionary *identity(NSDictionary *now) {
  NSString *path = [NSString stringWithFormat:@"State:/Network/Service/%@/IPv4", now[@"PrimaryService"]];
  return @{@"Service":now[@"PrimaryService"] ?: @"", @"Interface":now[@"PrimaryInterface"] ?: @"",
           @"Router":now[@"Router"] ?: @"", @"Addresses":value(path)[@"Addresses"] ?: @[]};
}

static BOOL hasProxy(NSDictionary *state) {
  for (NSString *name in @[@"HTTPEnable", @"HTTPSEnable", @"SOCKSEnable",
                            @"ProxyAutoConfigEnable", @"ProxyAutoDiscoveryEnable"]) {
    if ([state[name] boolValue]) return YES;
  }
  return NO;
}

static NSDictionary *proxies(void) {
  return CFBridgingRelease(SCDynamicStoreCopyProxies(store));
}

// Changes live only in configd's dynamic store. Do not commit to disk or
// overwrite a setting which the user or another manager changed during use.
static BOOL restore(void) {
  BOOL ok = YES;
  if (key && applied && [value(key) isEqual:applied]) {
    ok = original ? SCDynamicStoreSetValue(store, (__bridge CFStringRef)key, (__bridge CFDictionaryRef)original)
                  : SCDynamicStoreRemoveValue(store, (__bridge CFStringRef)key);
  }
  if (tun >= 0) { close(tun); tun = -1; }
  if (ok) {
    key = nil; original = nil; applied = nil;
    device = nil; service = nil; uplink = nil; physicalNetwork = nil;
    if (lockFD >= 0) { close(lockFD); lockFD = -1; }
  }
  active = NO;
  return ok;
}

static BOOL setConfig(NSString *entity, NSDictionary *entries) {
  key = [NSString stringWithFormat:@"Setup:/Network/Service/%@/%@", service, entity];
  original = value(key);
  NSMutableDictionary *next = [original mutableCopy] ?: [NSMutableDictionary dictionary];
  [next addEntriesFromDictionary:entries];
  applied = [next copy];
  return SCDynamicStoreSetValue(store, (__bridge CFStringRef)key, (__bridge CFDictionaryRef)applied);
}

static BOOL tool(NSString *file, NSArray *arguments, NSString *expected) {
  NSTask *task = [NSTask new];
  task.executableURL = [NSURL fileURLWithPath:file];
  task.arguments = arguments;
  task.environment = @{@"PATH":@"/usr/bin:/bin:/usr/sbin:/sbin", @"LC_ALL":@"C"};
  task.standardInput = NSFileHandle.fileHandleWithNullDevice;
  task.standardError = NSFileHandle.fileHandleWithNullDevice;
  NSPipe *pipe = [NSPipe pipe];
  task.standardOutput = pipe;
  if (![task launchAndReturnError:nil]) return NO;
  NSData *data = [pipe.fileHandleForReading readDataToEndOfFile];
  [task waitUntilExit];
  if (task.terminationStatus != 0) {
    fprintf(stderr, "Network setup utility failed (%s, %d)\n", file.lastPathComponent.UTF8String, task.terminationStatus);
    return NO;
  }
  if (!expected) return YES;
  NSString *text = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
  return [text containsString:[NSString stringWithFormat:@"interface: %@\n", expected]];
}

static BOOL routes(void) {
  return tool(@"/sbin/route", @[@"-n",@"get",@"-inet",@"1.1.1.1"], device)
      && tool(@"/sbin/route", @[@"-n",@"get",@"-inet",@"198.18.0.1"], device)
      && tool(@"/sbin/route", @[@"-n",@"get",@"-inet6",@"2606:4700:4700::1111"], device);
}

static BOOL openTunnel(void) {
  tun = socket(PF_SYSTEM, SOCK_DGRAM, SYSPROTO_CONTROL);
  if (tun < 0) return NO;
  fcntl(tun, F_SETFD, FD_CLOEXEC);
  struct ctl_info info = {0};
  strlcpy(info.ctl_name, UTUN_CONTROL_NAME, sizeof(info.ctl_name));
  if (ioctl(tun, CTLIOCGINFO, &info) == -1) return NO;
  struct sockaddr_ctl address = {0};
  address.sc_len = sizeof(address);
  address.sc_family = AF_SYSTEM;
  address.ss_sysaddr = AF_SYS_CONTROL;
  address.sc_id = info.ctl_id;
  if (connect(tun, (struct sockaddr *)&address, sizeof(address)) != 0) return NO;
  char name[IFNAMSIZ] = {0};
  socklen_t len = sizeof(name);
  if (getsockopt(tun, SYSPROTO_CONTROL, UTUN_OPT_IFNAME, name, &len) != 0) return NO;
  device = [NSString stringWithUTF8String:name];
  if (![device hasPrefix:@"utun"]) return NO;
  return tool(@"/sbin/ifconfig", @[device,@"inet",@"172.19.0.1",@"172.19.0.2",@"mtu",@"1500",@"up"], nil)
      && tool(@"/sbin/ifconfig", @[device,@"inet6",@"fdfe:dcba:9876::1",@"prefixlen",@"126",@"alias"], nil);
}

static BOOL activateTunnel(void) {
  // Interface-scoped routes disappear with the last descriptor. Never delete
  // or replace the physical default route or a pre-existing split route.
  // A zero destination (/1) shadows Darwin's scoped default lookup, even
  // for sockets using IP_BOUND_IF. Cover unicast with non-zero prefixes so
  // the physical route remains usable for Mihomo's own outbound connections.
  NSArray *prefixes = @[
    @"1.0.0.0/8", @"2.0.0.0/7", @"4.0.0.0/6", @"8.0.0.0/5",
    @"16.0.0.0/4", @"32.0.0.0/3", @"64.0.0.0/2", @"128.0.0.0/1",
    @"64:ff9b::/96", @"100::/8", @"200::/7", @"400::/6", @"800::/5",
    @"1000::/4", @"2000::/3", @"4000::/2", @"8000::/1"
  ];
  for (NSString *prefix in prefixes) {
    NSString *family = [prefix containsString:@":"] ? @"-inet6" : @"-inet";
    if (!tool(@"/sbin/route", @[@"-n",@"add",family,@"-net",prefix,@"-interface",device], nil)) return NO;
  }
  lastRouteCheck = CFAbsoluteTimeGetCurrent();
  return routes() && setConfig(@"DNS", @{@"ServerAddresses":@[@"172.19.0.2"]});
}

static BOOL proxyReady(void) {
  NSDictionary *state = proxies();
  for (NSString *k in applied) {
    if (([k hasPrefix:@"HTTP"] || [k hasPrefix:@"SOCKS"]) && ![state[k] isEqual:applied[k]]) return NO;
  }
  return YES;
}

static BOOL activateProxy(uint16_t port) {
  if (port < 1024 || !setConfig(@"Proxies", @{
    @"HTTPEnable":@1, @"HTTPProxy":@"127.0.0.1", @"HTTPPort":@(port),
    @"HTTPSEnable":@1, @"HTTPSProxy":@"127.0.0.1", @"HTTPSPort":@(port),
    @"SOCKSEnable":@1, @"SOCKSProxy":@"127.0.0.1", @"SOCKSPort":@(port)
  })) return NO;
  for (int i = 0; i < 60; i++) {
    if (proxyReady()) return YES;
    usleep(50000);
  }
  return NO;
}

static char command(char op, uint16_t port) {
  if (op == 'S') return restore() ? 'Y' : 'F';
  if (op == 'H') {
    if (!active) return 'F';
    if (![identity(primary()) isEqual:physicalNetwork]) return 'N';
    if (![value(key) isEqual:applied]) return 'F';
    if (tun < 0) return proxyReady() ? 'Y' : 'F';
    if (!if_nametoindex(device.UTF8String)) return 'F';
    if (CFAbsoluteTimeGetCurrent() - lastRouteCheck < 30) return 'Y';
    lastRouteCheck = CFAbsoluteTimeGetCurrent();
    return routes() ? 'Y' : 'F';
  }
  if (op == 'A' && tun >= 0 && !active) {
    active = activateTunnel();
    return active ? 'Y' : 'F';
  }
  if ((op != 'P' && op != 'T') || active || lockFD >= 0) return 'F';
  lockFD = open("/private/var/run/dev.autoclash.session", O_CREAT | O_CLOEXEC | O_NOFOLLOW | O_RDWR, 0600);
  if (lockFD < 0 || flock(lockFD, LOCK_EX | LOCK_NB) != 0) return 'B';
  NSDictionary *now = primary();
  service = now[@"PrimaryService"];
  uplink = now[@"PrimaryInterface"];
  if (!service.length || !uplink.length || !if_nametoindex(uplink.UTF8String)) return 'F';
  if ([uplink hasPrefix:@"utun"] || hasProxy(proxies())) return 'B';
  physicalNetwork = identity(now);
  if (op == 'T') return openTunnel() ? 'Y' : 'F';
  active = activateProxy(port);
  return active ? 'Y' : 'F';
}

static BOOL reply(int client, char result, BOOL passFD) {
  uint32_t index = htonl(uplink ? if_nametoindex(uplink.UTF8String) : 0);
  unsigned char bytes[5] = {result};
  memcpy(bytes + 1, &index, 4);
  struct iovec iov = {bytes, sizeof(bytes)};
  struct msghdr msg = {0};
  msg.msg_iov = &iov;
  msg.msg_iovlen = 1;
  char control[CMSG_SPACE(sizeof(int))] = {0};
  if (passFD) {
    msg.msg_control = control;
    msg.msg_controllen = sizeof(control);
    struct cmsghdr *c = CMSG_FIRSTHDR(&msg);
    c->cmsg_level = SOL_SOCKET;
    c->cmsg_type = SCM_RIGHTS;
    c->cmsg_len = CMSG_LEN(sizeof(int));
    memcpy(CMSG_DATA(c), &tun, sizeof(tun));
  }
  return sendmsg(client, &msg, 0) == sizeof(bytes);
}

int main(int argc, const char *argv[]) {
  @autoreleasepool {
    if (geteuid() != 0 || argc != 4) return 2;
    int client = socket(AF_UNIX, SOCK_STREAM, 0);
    if (client < 0) return 2;
    fcntl(client, F_SETFD, FD_CLOEXEC);
    struct sockaddr_un addr = {0};
    addr.sun_family = AF_UNIX;
    addr.sun_len = sizeof(addr);
    if (strlcpy(addr.sun_path, argv[1], sizeof(addr.sun_path)) >= sizeof(addr.sun_path)
        || connect(client, (struct sockaddr *)&addr, sizeof(addr)) != 0) return 2;
    uid_t uid; gid_t gid; pid_t pid;
    socklen_t size = sizeof(pid);
    if (getpeereid(client, &uid, &gid) || uid == 0 || uid != atoi(argv[2])
        || getsockopt(client, SOL_LOCAL, LOCAL_PEERPID, &pid, &size) || pid != atoi(argv[3])) return 2;

    signal(SIGPIPE, SIG_IGN);
    signal(SIGINT, terminate);
    signal(SIGTERM, terminate);
    signal(SIGHUP, terminate);
    store = SCDynamicStoreCreate(NULL, CFSTR("AutoClash"), NULL, NULL);
    if (!store) return 2;
    struct timeval timeout = {5, 0};
    setsockopt(client, SOL_SOCKET, SO_RCVTIMEO, &timeout, sizeof(timeout));
    struct pollfd item = {client, POLLIN, 0};
    while (!exiting) {
      @autoreleasepool {
        int ready = poll(&item, 1, active || tun >= 0 ? 30000 : 300000);
        if (ready <= 0 || !(item.revents & POLLIN)) break;
        unsigned char input[3];
        if (recv(client, input, 3, MSG_WAITALL) != 3) break;
        char result = command(input[0], ((uint16_t)input[1] << 8) | input[2]);
        if (result != 'Y') fprintf(stderr, "Network helper stage %u returned %c\n", input[0], result);
        if (result != 'Y' && !restore()) break;
        if (!reply(client, result, result == 'Y' && input[0] == 'T')) break;
      }
    }
    for (int i = 0; i < 3 && !restore(); i++) usleep(100000);
    close(client);
    CFRelease(store);
  }
  return 0;
}
