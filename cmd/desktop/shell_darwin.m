#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

extern void goDesktopWillTerminate(void);

@interface EconumoShell : NSObject <NSApplicationDelegate, WKNavigationDelegate, WKUIDelegate, WKDownloadDelegate>
@property(nonatomic, strong) NSURL *appURL;
@property(nonatomic, strong) NSWindow *window;
@property(nonatomic, strong) WKWebView *webView;
@property(nonatomic, strong) NSMapTable<WKDownload *, NSURL *> *downloads;
@property(nonatomic, strong) NSHashTable<WKDownload *> *reportedDownloads;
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

	// The app delegate is the last responder, so Reload reaches -reloadPage: wherever focus is.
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

@implementation EconumoShell

- (BOOL)isAppURL:(NSURL *)url {
	NSString *host = url.host.lowercaseString;
	BOOL local = [host isEqualToString:@"127.0.0.1"] || [host isEqualToString:@"localhost"];
	return local && url.port != nil && [url.port isEqualToNumber:self.appURL.port];
}

- (void)openExternally:(NSURL *)url {
	if (url != nil && isWebURL(url)) {
		[[NSWorkspace sharedWorkspace] openURL:url];
	}
}

- (void)applicationDidFinishLaunching:(NSNotification *)notification {
	self.downloads = [NSMapTable strongToStrongObjectsMapTable];
	self.reportedDownloads = [NSHashTable hashTableWithOptions:NSPointerFunctionsStrongMemory];

	WKWebViewConfiguration *config = [[WKWebViewConfiguration alloc] init];
	config.websiteDataStore = [WKWebsiteDataStore defaultDataStore];
	self.webView = [[WKWebView alloc] initWithFrame:NSMakeRect(0, 0, 1280, 800) configuration:config];
	self.webView.navigationDelegate = self;
	self.webView.UIDelegate = self;
#ifdef ECONUMO_DESKTOP_INSPECTABLE
	// Only `make desktop-run` defines it: distributed builds must not let Web Inspector attach.
	if (@available(macOS 13.3, *)) {
		self.webView.inspectable = YES;
	}
#endif

	NSWindowStyleMask style = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable |
		NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable;
	self.window = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 1280, 800)
	                                          styleMask:style
	                                            backing:NSBackingStoreBuffered
	                                              defer:NO];
	// Closing only hides the window: the app stays in the Dock and a Dock click shows it again.
	self.window.releasedWhenClosed = NO;
	self.window.title = @"Econumo";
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
	// Checked first: a CSV export is an <a download> on a blob: URL, which has no host.
	if (action.shouldPerformDownload) {
		decisionHandler(WKNavigationActionPolicyDownload);
		return;
	}
	NSURL *url = action.request.URL;
	BOOL topLevel = action.targetFrame == nil || action.targetFrame.isMainFrame;
	if (topLevel && isWebURL(url) && ![self isAppURL:url]) {
		[self openExternally:url];
		decisionHandler(WKNavigationActionPolicyCancel);
		return;
	}
	decisionHandler(WKNavigationActionPolicyAllow);
}

- (void)webView:(WKWebView *)webView
	decidePolicyForNavigationResponse:(WKNavigationResponse *)response
	                  decisionHandler:(void (^)(WKNavigationResponsePolicy))decisionHandler {
	BOOL attachment = NO;
	if ([response.response isKindOfClass:[NSHTTPURLResponse class]]) {
		NSString *disposition = [(NSHTTPURLResponse *)response.response valueForHTTPHeaderField:@"Content-Disposition"];
		attachment = [disposition.lowercaseString hasPrefix:@"attachment"];
	}
	if (attachment || !response.canShowMIMEType) {
		decisionHandler(WKNavigationResponsePolicyDownload);
		return;
	}
	decisionHandler(WKNavigationResponsePolicyAllow);
}

- (void)webView:(WKWebView *)webView navigationAction:(WKNavigationAction *)action didBecomeDownload:(WKDownload *)download {
	download.delegate = self;
}

- (void)webView:(WKWebView *)webView navigationResponse:(WKNavigationResponse *)response didBecomeDownload:(WKDownload *)download {
	download.delegate = self;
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
	[self openExternally:action.request.URL];
	return nil;
}

- (void)reloadPage:(id)sender {
	[self.webView reload];
}

@end

void econumo_run_window(const char *url) {
	@autoreleasepool {
		[NSApplication sharedApplication];
		[NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
		shell = [[EconumoShell alloc] init];
		shell.appURL = [NSURL URLWithString:[NSString stringWithUTF8String:url]];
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
