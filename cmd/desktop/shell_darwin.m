#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

extern void goDesktopWillTerminate(void);
extern int goDesktopKeepsInWindow(char *url, int bootstrapping);
extern int goDesktopAllowsDownload(char *url);
extern void goDesktopMessage(char *origin, char *body);
extern unsigned long long goDesktopNavigationCommitted(void);
extern void goDesktopLoadFailed(char *url);
extern void goDesktopSwitch(void);

@interface EconumoShell : NSObject <NSApplicationDelegate, WKNavigationDelegate, WKUIDelegate, WKDownloadDelegate, WKScriptMessageHandler>
@property(nonatomic, strong) NSURL *appURL;
@property(nonatomic, copy) NSString *initialTitle;
@property(nonatomic, copy) NSString *userAgentSuffix;
@property(nonatomic, assign) BOOL inspectable;
@property(nonatomic, strong) NSWindow *window;
@property(nonatomic, strong) WKWebView *webView;
@property(nonatomic, strong) NSMapTable<WKDownload *, NSURL *> *downloads;
@property(nonatomic, strong) NSHashTable<WKDownload *> *reportedDownloads;
// The main-frame navigation whose failure is reported, and the URL it is loading.
@property(nonatomic, strong) WKNavigation *latestNavigation;
@property(nonatomic, copy) NSString *latestURL;
// The controller's generation of the document on screen; a queued eval runs only while it matches.
@property(nonatomic, assign) unsigned long long generation;
// about:blank stays in the window only until the first page.
@property(nonatomic, assign) BOOL navigated;
@end

static EconumoShell *shell;

static NSMenuItem *menuItem(NSString *title, SEL action, NSString *key, NSEventModifierFlags mods) {
	NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:title action:action keyEquivalent:key];
	item.keyEquivalentModifierMask = mods;
	return item;
}

static NSMenuItem *submenu(NSMenu *menu) {
	NSMenuItem *item = [[NSMenuItem alloc] init];
	item.submenu = menu;
	return item;
}

// Without a main menu Cocoa delivers no Cmd+C/V/X/A/Z/Q, so the page never
// sees them; the standard selectors travel the responder chain to WKWebView.
static NSMenu *buildMainMenu(void) {
	NSEventModifierFlags cmd = NSEventModifierFlagCommand;
	NSMenu *bar = [[NSMenu alloc] init];

	NSMenu *app = [[NSMenu alloc] initWithTitle:@"Econumo"];
	[app addItem:menuItem(@"About Econumo", @selector(orderFrontStandardAboutPanel:), @"", 0)];
	[app addItem:[NSMenuItem separatorItem]];
	[app addItem:menuItem(@"Switch Location\u2026", @selector(switchLocation:), @"", 0)];
	[app addItem:[NSMenuItem separatorItem]];
	[app addItem:menuItem(@"Hide Econumo", @selector(hide:), @"h", cmd)];
	[app addItem:menuItem(@"Hide Others", @selector(hideOtherApplications:), @"h", cmd | NSEventModifierFlagOption)];
	[app addItem:menuItem(@"Show All", @selector(unhideAllApplications:), @"", 0)];
	[app addItem:[NSMenuItem separatorItem]];
	[app addItem:menuItem(@"Quit Econumo", @selector(terminate:), @"q", cmd)];
	[bar addItem:submenu(app)];

	NSMenu *edit = [[NSMenu alloc] initWithTitle:@"Edit"];
	[edit addItem:menuItem(@"Undo", @selector(undo:), @"z", cmd)];
	[edit addItem:menuItem(@"Redo", @selector(redo:), @"z", cmd | NSEventModifierFlagShift)];
	[edit addItem:[NSMenuItem separatorItem]];
	[edit addItem:menuItem(@"Cut", @selector(cut:), @"x", cmd)];
	[edit addItem:menuItem(@"Copy", @selector(copy:), @"c", cmd)];
	[edit addItem:menuItem(@"Paste", @selector(paste:), @"v", cmd)];
	[edit addItem:menuItem(@"Select All", @selector(selectAll:), @"a", cmd)];
	[bar addItem:submenu(edit)];

	// The app delegate is the last responder, so Reload (and Switch Location) reach it wherever focus is.
	NSMenu *view = [[NSMenu alloc] initWithTitle:@"View"];
	[view addItem:menuItem(@"Reload", @selector(reloadPage:), @"r", cmd)];
	[bar addItem:submenu(view)];

	NSMenu *window = [[NSMenu alloc] initWithTitle:@"Window"];
	[window addItem:menuItem(@"Minimize", @selector(performMiniaturize:), @"m", cmd)];
	[window addItem:menuItem(@"Zoom", @selector(performZoom:), @"", 0)];
	[window addItem:[NSMenuItem separatorItem]];
	[window addItem:menuItem(@"Close", @selector(performClose:), @"w", cmd)];
	[bar addItem:submenu(window)];
	[NSApp setWindowsMenu:window];

	return bar;
}

static BOOL isWebURL(NSURL *url) {
	NSString *scheme = url.scheme.lowercaseString;
	return [scheme isEqualToString:@"http"] || [scheme isEqualToString:@"https"];
}

static BOOL openExternally(NSURL *url) {
	return url != nil && isWebURL(url) && [[NSWorkspace sharedWorkspace] openURL:url];
}

// A refused loopback navigation lost a race with a location switch; it carries
// the desktop key, so it never goes to the browser (isLoopbackURL in navpolicy.go).
static BOOL isLoopbackURL(NSURL *url) {
	NSString *host = url.host.lowercaseString;
	return [host isEqualToString:@"127.0.0.1"] || [host isEqualToString:@"localhost"] || [host isEqualToString:@"::1"];
}

static char *cstr(NSString *s) {
	return (char *)(s.UTF8String ?: "");
}

// scheme://host[:port] with the scheme's default port left out, the form the
// controller's originOf produces.
static NSString *originString(WKSecurityOrigin *origin) {
	NSString *scheme = origin.protocol.lowercaseString;
	NSString *host = origin.host.lowercaseString;
	if ([host containsString:@":"] && ![host hasPrefix:@"["]) {
		host = [NSString stringWithFormat:@"[%@]", host];
	}
	NSInteger port = origin.port;
	BOOL defaultPort = port == 0 || ([scheme isEqualToString:@"http"] && port == 80) ||
		([scheme isEqualToString:@"https"] && port == 443);
	if (defaultPort) {
		return [NSString stringWithFormat:@"%@://%@", scheme, host];
	}
	return [NSString stringWithFormat:@"%@://%@:%ld", scheme, host, (long)port];
}

@implementation EconumoShell

- (void)applicationDidFinishLaunching:(NSNotification *)notification {
	self.downloads = [NSMapTable strongToStrongObjectsMapTable];
	self.reportedDownloads = [NSHashTable hashTableWithOptions:NSPointerFunctionsStrongMemory];

	// The web view copies its configuration, so all of it is set before init.
	WKWebViewConfiguration *config = [[WKWebViewConfiguration alloc] init];
	config.websiteDataStore = [WKWebsiteDataStore defaultDataStore];
	config.applicationNameForUserAgent = self.userAgentSuffix;
	[config.userContentController addScriptMessageHandler:self name:@"econumo"];
	self.webView = [[WKWebView alloc] initWithFrame:NSMakeRect(0, 0, 1280, 800) configuration:config];
	self.webView.navigationDelegate = self;
	self.webView.UIDelegate = self;
	// Only `make desktop-run` and builds tagged inspectable (test builds) turn it
	// on: distributed builds must not let Web Inspector attach.
	BOOL inspectable = self.inspectable;
#ifdef ECONUMO_DESKTOP_INSPECTABLE
	inspectable = YES;
#endif
	if (inspectable) {
		if (@available(macOS 13.3, *)) {
			self.webView.inspectable = YES;
		}
	}

	NSWindowStyleMask style = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable |
		NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable;
	self.window = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 1280, 800)
	                                          styleMask:style
	                                            backing:NSBackingStoreBuffered
	                                              defer:NO];
	// Closing only hides the window: the app stays in the Dock and a Dock click shows it again.
	self.window.releasedWhenClosed = NO;
	self.window.title = self.initialTitle.length > 0 ? self.initialTitle : @"Econumo";
	self.window.contentMinSize = NSMakeSize(900, 600);
	self.window.contentView = self.webView;
	[self.window center];
	[self.window setFrameAutosaveName:@"EconumoMain"];

	[self.webView loadRequest:[NSURLRequest requestWithURL:self.appURL]];
	[self.window makeKeyAndOrderFront:nil];
	[NSApp activateIgnoringOtherApps:YES];
}

- (BOOL)applicationShouldHandleReopen:(NSApplication *)sender hasVisibleWindows:(BOOL)flag {
	if (!flag) {
		[self.window makeKeyAndOrderFront:nil];
	}
	return YES;
}

- (BOOL)applicationShouldTerminateAfterLastWindowClosed:(NSApplication *)sender {
	return NO;
}

- (void)applicationWillTerminate:(NSNotification *)notification {
	goDesktopWillTerminate();
}

- (void)webView:(WKWebView *)webView
	decidePolicyForNavigationAction:(WKNavigationAction *)action
	                decisionHandler:(void (^)(WKNavigationActionPolicy))decisionHandler {
	NSURL *url = action.request.URL;
	// Checked first: a CSV export is an <a download> on a blob: URL, which has no host.
	if (action.shouldPerformDownload) {
		BOOL allowed = goDesktopAllowsDownload(cstr(url.absoluteString)) != 0;
		decisionHandler(allowed ? WKNavigationActionPolicyDownload : WKNavigationActionPolicyCancel);
		return;
	}
	// A nil target frame is a new window, which createWebViewWithConfiguration sends to the browser.
	BOOL topLevel = action.targetFrame == nil || action.targetFrame.isMainFrame;
	if (topLevel) {
		if (!goDesktopKeepsInWindow(cstr(url.absoluteString), self.navigated ? 0 : 1)) {
			decisionHandler(WKNavigationActionPolicyCancel);
			if (!isLoopbackURL(url)) {
				openExternally(url);
			}
			return;
		}
		if (action.targetFrame != nil && ![url.absoluteString isEqualToString:@"about:blank"]) {
			self.navigated = YES;
		}
	}
	decisionHandler(WKNavigationActionPolicyAllow);
}

- (void)webView:(WKWebView *)webView
	decidePolicyForNavigationResponse:(WKNavigationResponse *)response
	                  decisionHandler:(void (^)(WKNavigationResponsePolicy))decisionHandler {
	NSString *url = response.response.URL.absoluteString;
	BOOL attachment = NO;
	if ([response.response isKindOfClass:[NSHTTPURLResponse class]]) {
		NSHTTPURLResponse *http = (NSHTTPURLResponse *)response.response;
		// A cold proxy answers 404/503 with a page of its own; the controller
		// keeps only Cloud failures, so local pages are never affected.
		if (response.isForMainFrame && http.statusCode >= 400) {
			goDesktopLoadFailed(cstr(url));
		}
		attachment = [[http valueForHTTPHeaderField:@"Content-Disposition"].lowercaseString hasPrefix:@"attachment"];
	}
	if (attachment || !response.canShowMIMEType) {
		BOOL allowed = goDesktopAllowsDownload(cstr(url)) != 0;
		decisionHandler(allowed ? WKNavigationResponsePolicyDownload : WKNavigationResponsePolicyCancel);
		return;
	}
	decisionHandler(WKNavigationResponsePolicyAllow);
}

- (void)webView:(WKWebView *)webView didStartProvisionalNavigation:(WKNavigation *)navigation {
	self.latestNavigation = navigation;
	self.latestURL = webView.URL.absoluteString;
}

- (void)webView:(WKWebView *)webView didReceiveServerRedirectForProvisionalNavigation:(WKNavigation *)navigation {
	if (navigation == self.latestNavigation) {
		self.latestURL = webView.URL.absoluteString;
	}
}

// The generation moves on commit, not on start: a navigation that never
// replaces the document (a 204, a response turned into a download, a cancel)
// keeps the current page's generation, so its pending replies still arrive.
// Same-document navigations (fragment, pushState) never commit.
- (void)webView:(WKWebView *)webView didCommitNavigation:(WKNavigation *)navigation {
	self.generation = goDesktopNavigationCommitted();
}

- (void)webView:(WKWebView *)webView didFailProvisionalNavigation:(WKNavigation *)navigation withError:(NSError *)error {
	[self reportFailure:error ofNavigation:navigation];
}

- (void)webView:(WKWebView *)webView didFailNavigation:(WKNavigation *)navigation withError:(NSError *)error {
	[self reportFailure:error ofNavigation:navigation];
}

- (void)reportFailure:(NSError *)error ofNavigation:(WKNavigation *)navigation {
	if (navigation != self.latestNavigation) {
		return;
	}
	if ([error.domain isEqualToString:NSURLErrorDomain] && error.code == NSURLErrorCancelled) {
		return;
	}
	// WebKitErrorFrameLoadInterruptedByPolicyChange: a response answered with
	// Download or Cancel (a Cloud export, a refused download) ends this way.
	if ([error.domain isEqualToString:@"WebKitErrorDomain"] && error.code == 102) {
		return;
	}
	self.latestNavigation = nil;
	NSString *url = self.latestURL;
	id failing = error.userInfo[NSURLErrorFailingURLErrorKey];
	if ([failing isKindOfClass:[NSURL class]]) {
		url = [(NSURL *)failing absoluteString];
	}
	goDesktopLoadFailed(cstr(url));
}

- (void)userContentController:(WKUserContentController *)userContentController
      didReceiveScriptMessage:(WKScriptMessage *)message {
	if (!message.frameInfo.isMainFrame || ![message.body isKindOfClass:[NSString class]]) {
		return;
	}
	goDesktopMessage(cstr(originString(message.frameInfo.securityOrigin)), cstr((NSString *)message.body));
}

- (void)webView:(WKWebView *)webView navigationAction:(WKNavigationAction *)action didBecomeDownload:(WKDownload *)download {
	download.delegate = self;
}

- (void)webView:(WKWebView *)webView navigationResponse:(WKNavigationResponse *)response didBecomeDownload:(WKDownload *)download {
	download.delegate = self;
}

- (void)download:(WKDownload *)download
	willPerformHTTPRedirection:(NSHTTPURLResponse *)response
	                newRequest:(NSURLRequest *)request
	           decisionHandler:(void (^)(WKDownloadRedirectPolicy))decisionHandler {
	BOOL allowed = goDesktopAllowsDownload(cstr(request.URL.absoluteString)) != 0;
	decisionHandler(allowed ? WKDownloadRedirectPolicyAllow : WKDownloadRedirectPolicyCancel);
}

// WebKit refuses to overwrite, so a taken name gets " (n)" before its extension.
- (NSURL *)freeDownloadURL:(NSString *)suggested {
	NSURL *dir = [[NSFileManager defaultManager] URLsForDirectory:NSDownloadsDirectory inDomains:NSUserDomainMask].firstObject;
	NSString *name = suggested.lastPathComponent;
	if (name.length == 0 || [name isEqualToString:@"/"]) {
		name = @"download";
	}
	NSString *base = name.stringByDeletingPathExtension;
	NSString *ext = name.pathExtension;
	NSURL *candidate = [dir URLByAppendingPathComponent:name];
	for (NSInteger n = 1; [[NSFileManager defaultManager] fileExistsAtPath:candidate.path]; n++) {
		NSString *numbered = [NSString stringWithFormat:@"%@ (%ld)", base, (long)n];
		if (ext.length > 0) {
			numbered = [numbered stringByAppendingPathExtension:ext];
		}
		candidate = [dir URLByAppendingPathComponent:numbered];
	}
	return candidate;
}

- (void)download:(WKDownload *)download
	decideDestinationUsingResponse:(NSURLResponse *)response
	             suggestedFilename:(NSString *)suggestedFilename
	             completionHandler:(void (^)(NSURL *destination))completionHandler {
	NSURL *destination = [self freeDownloadURL:suggestedFilename];
	if (destination == nil) {
		[self.reportedDownloads addObject:download];
		[self showDownloadFailure:nil];
		completionHandler(nil);
		return;
	}
	[self.downloads setObject:destination forKey:download];
	completionHandler(destination);
}

- (void)downloadDidFinish:(WKDownload *)download {
	NSURL *destination = [self.downloads objectForKey:download];
	[self.downloads removeObjectForKey:download];
	if (destination != nil) {
		[[NSWorkspace sharedWorkspace] activateFileViewerSelectingURLs:@[ destination ]];
	}
}

// The page cannot tell that a download failed (the sandbox may refuse the write
// to Downloads), so the window says it. Closing only hides the window, so it is
// shown first.
- (void)showDownloadFailure:(NSString *)detail {
	NSAlert *alert = [[NSAlert alloc] init];
	alert.alertStyle = NSAlertStyleWarning;
	alert.messageText = @"The download failed";
	alert.informativeText = detail.length > 0 ? detail : @"The file could not be saved to Downloads.";
	[self.window makeKeyAndOrderFront:nil];
	[alert beginSheetModalForWindow:self.window completionHandler:nil];
}

- (void)download:(WKDownload *)download didFailWithError:(NSError *)error resumeData:(NSData *)resumeData {
	[self.downloads removeObjectForKey:download];
	NSLog(@"econumo: download failed: %@", error.localizedDescription);
	// Already reported when there was no Downloads folder to save to.
	if ([self.reportedDownloads containsObject:download]) {
		[self.reportedDownloads removeObject:download];
		return;
	}
	[self showDownloadFailure:error.localizedDescription];
}

- (void)webView:(WKWebView *)webView
	runOpenPanelWithParameters:(WKOpenPanelParameters *)parameters
	          initiatedByFrame:(WKFrameInfo *)frame
	         completionHandler:(void (^)(NSArray<NSURL *> *URLs))completionHandler {
	NSOpenPanel *panel = [NSOpenPanel openPanel];
	panel.canChooseFiles = YES;
	panel.canChooseDirectories = parameters.allowsDirectories;
	panel.allowsMultipleSelection = parameters.allowsMultipleSelection;
	[panel beginSheetModalForWindow:self.window
	              completionHandler:^(NSModalResponse result) {
		completionHandler(result == NSModalResponseOK ? panel.URLs : nil);
	}];
}

// target=_blank and window.open go to the browser, app pages included: loading them here
// would replace the SPA in the only window with no way back.
- (WKWebView *)webView:(WKWebView *)webView
	createWebViewWithConfiguration:(WKWebViewConfiguration *)configuration
	           forNavigationAction:(WKNavigationAction *)action
	                windowFeatures:(WKWindowFeatures *)windowFeatures {
	openExternally(action.request.URL);
	return nil;
}

- (void)reloadPage:(id)sender {
	[self.webView reload];
}

- (void)switchLocation:(id)sender {
	goDesktopSwitch();
}

@end

void econumo_run_window(const char *url, const char *title, const char *uaSuffix, int inspectable) {
	@autoreleasepool {
		[NSApplication sharedApplication];
		[NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
		shell = [[EconumoShell alloc] init];
		shell.appURL = [NSURL URLWithString:[NSString stringWithUTF8String:url]];
		shell.initialTitle = [NSString stringWithUTF8String:title];
		shell.userAgentSuffix = [NSString stringWithUTF8String:uaSuffix];
		shell.inspectable = inspectable != 0;
		NSApp.delegate = shell;
		NSApp.mainMenu = buildMainMenu();
		[NSApp run];
	}
}

void econumo_terminate(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		[NSApp terminate:nil];
	});
}

// The window calls below may come from any goroutine: the C strings are copied
// here, and the work runs later on the main thread, never blocking the caller.

void econumo_navigate(const char *url) {
	NSString *s = [NSString stringWithUTF8String:url];
	dispatch_async(dispatch_get_main_queue(), ^{
		NSURL *u = s != nil ? [NSURL URLWithString:s] : nil;
		if (u == nil) {
			return;
		}
		if (shell.webView == nil) {
			shell.appURL = u;
			return;
		}
		[shell.webView loadRequest:[NSURLRequest requestWithURL:u]];
	});
}

void econumo_eval(const char *js, unsigned long long generation) {
	NSString *s = [NSString stringWithUTF8String:js];
	dispatch_async(dispatch_get_main_queue(), ^{
		if (s == nil || shell.webView == nil || shell.generation != generation) {
			return;
		}
		[shell.webView evaluateJavaScript:s completionHandler:nil];
	});
}

void econumo_front(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		[NSApp unhide:nil];
		if (shell.window.isMiniaturized) {
			[shell.window deminiaturize:nil];
		}
		[NSApp activateIgnoringOtherApps:YES];
		[shell.window makeKeyAndOrderFront:nil];
	});
}

void econumo_set_title(const char *title) {
	NSString *s = [NSString stringWithUTF8String:title];
	dispatch_async(dispatch_get_main_queue(), ^{
		if (s != nil) {
			shell.window.title = s;
		}
	});
}

// The bridge calls this from the controller's worker, and NSWorkspace belongs
// to the main thread, so the open runs there and the worker waits for its
// answer. The main thread waits on the worker only at quit, bounded by
// shutdownWait.
int econumo_open_externally(const char *url) {
	NSString *s = [NSString stringWithUTF8String:url];
	if (s == nil) {
		return 0;
	}
	__block BOOL opened = NO;
	void (^open)(void) = ^{
		opened = openExternally([NSURL URLWithString:s]);
	};
	if ([NSThread isMainThread]) {
		open();
	} else {
		dispatch_sync(dispatch_get_main_queue(), open);
	}
	return opened ? 1 : 0;
}
