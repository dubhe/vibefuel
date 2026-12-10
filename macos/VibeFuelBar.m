#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#import <math.h>
#import <stdint.h>

static BOOL IsChineseLocale(NSString *apiLang) {
    if ([apiLang isKindOfClass:[NSString class]] && [apiLang.lowercaseString hasPrefix:@"zh"]) {
        return YES;
    }
    NSString *pref = [[NSLocale preferredLanguages] firstObject] ?: @"en";
    return [pref.lowercaseString hasPrefix:@"zh"];
}

static BOOL IsDarkAppearance(NSAppearance *appearance) {
    if (!appearance) {
        appearance = [NSAppearance currentDrawingAppearance] ?: [NSApp effectiveAppearance];
    }
    NSAppearanceName match = [appearance bestMatchFromAppearancesWithNames:@[
        NSAppearanceNameAqua,
        NSAppearanceNameDarkAqua,
        NSAppearanceNameVibrantLight,
        NSAppearanceNameVibrantDark
    ]];
    return [match isEqualToString:NSAppearanceNameDarkAqua] || [match isEqualToString:NSAppearanceNameVibrantDark];
}

static NSColor *HighContrastInk(BOOL dark, CGFloat alpha) {
    return dark
        ? [NSColor colorWithSRGBRed:1.0 green:1.0 blue:1.0 alpha:alpha]
        : [NSColor colorWithSRGBRed:0.06 green:0.07 blue:0.09 alpha:alpha];
}

static NSColor *StateTextColor(NSString *state, BOOL dark) {
    if ([state isEqualToString:@"crit"]) {
        return dark
            ? [NSColor colorWithSRGBRed:1.00 green:0.40 blue:0.37 alpha:1.0]
            : [NSColor colorWithSRGBRed:0.84 green:0.14 blue:0.14 alpha:1.0];
    }
    if ([state isEqualToString:@"burn"]) {
        return dark
            ? [NSColor colorWithSRGBRed:1.00 green:0.71 blue:0.22 alpha:1.0]
            : [NSColor colorWithSRGBRed:0.86 green:0.42 blue:0.02 alpha:1.0];
    }
    if ([state isEqualToString:@"exhausted"]) {
        return HighContrastInk(dark, 0.72);
    }
    return HighContrastInk(dark, 0.98);
}

static NSColor *VendorBrandColor(NSString *key, BOOL dark, CGFloat alpha) {
    if ([key isEqualToString:@"CC"]) {
        return dark
            ? [NSColor colorWithSRGBRed:0.90 green:0.52 blue:0.40 alpha:alpha]
            : [NSColor colorWithSRGBRed:0.76 green:0.25 blue:0.05 alpha:alpha];
    }
    if ([key isEqualToString:@"Agy"]) {
        return dark
            ? [NSColor colorWithSRGBRed:0.56 green:0.51 blue:0.96 alpha:alpha]
            : [NSColor colorWithSRGBRed:0.43 green:0.16 blue:0.85 alpha:alpha];
    }
    return HighContrastInk(dark, alpha);
}

static void DrawVendorLogo(CGFloat x, CGFloat cy, CGFloat size, NSString *key, BOOL dark) {
    CGFloat cx = x + size * 0.5;
    if ([key isEqualToString:@"CC"]) {
        NSColor *col = VendorBrandColor(@"CC", dark, 0.98);
        [col setStroke];
        [col setFill];
        for (int i = 0; i < 12; i++) {
            double ang = (double)i * (M_PI / 6.0) + 0.13;
            CGFloat rIn = 1.25;
            CGFloat rOut = (i % 2 == 0) ? (size * 0.46) : (size * 0.37);
            NSBezierPath *ray = [NSBezierPath bezierPath];
            [ray moveToPoint:NSMakePoint(cx + cos(ang) * rIn, cy + sin(ang) * rIn)];
            [ray lineToPoint:NSMakePoint(cx + cos(ang) * rOut, cy + sin(ang) * rOut)];
            ray.lineWidth = 1.35;
            ray.lineCapStyle = NSLineCapStyleRound;
            [ray stroke];
        }
        [[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(cx - 1.6, cy - 1.6, 3.2, 3.2)] fill];
        return;
    }

    if ([key isEqualToString:@"Cdx"]) {
        [NSGraphicsContext saveGraphicsState];
        [HighContrastInk(dark, 0.95) setStroke];
        for (int i = 0; i < 6; i++) {
            [NSGraphicsContext saveGraphicsState];
            NSAffineTransform *xf = [NSAffineTransform transform];
            [xf translateXBy:cx yBy:cy];
            [xf rotateByDegrees:(CGFloat)(i * 60.0)];
            [xf concat];
            NSBezierPath *loop = [NSBezierPath bezierPathWithRoundedRect:NSMakeRect(-1.15, -3.85, 4.15, 6.75) xRadius:2.05 yRadius:2.05];
            loop.lineWidth = 1.18;
            [loop stroke];
            [NSGraphicsContext restoreGraphicsState];
        }
        [NSGraphicsContext restoreGraphicsState];
        return;
    }

    if ([key isEqualToString:@"Agy"]) {
        CGFloat r = size * 0.48;
        CGFloat k = r * 0.16;
        NSBezierPath *star = [NSBezierPath bezierPath];
        [star moveToPoint:NSMakePoint(cx, cy + r)];
        [star curveToPoint:NSMakePoint(cx + r, cy) controlPoint1:NSMakePoint(cx + k, cy + k) controlPoint2:NSMakePoint(cx + k, cy + k)];
        [star curveToPoint:NSMakePoint(cx, cy - r) controlPoint1:NSMakePoint(cx + k, cy - k) controlPoint2:NSMakePoint(cx + k, cy - k)];
        [star curveToPoint:NSMakePoint(cx - r, cy) controlPoint1:NSMakePoint(cx - k, cy - k) controlPoint2:NSMakePoint(cx - k, cy - k)];
        [star curveToPoint:NSMakePoint(cx, cy + r) controlPoint1:NSMakePoint(cx - k, cy + k) controlPoint2:NSMakePoint(cx - k, cy + k)];
        [star closePath];
        [VendorBrandColor(@"Agy", dark, 0.98) setFill];
        [star fill];
        return;
    }

    if ([key isEqualToString:@"Cur"]) {
        CGFloat r = size * 0.46;
        CGFloat dx = r * 0.8660254;
        CGFloat dy = r * 0.5;
        NSPoint pTop = NSMakePoint(cx, cy + r), pTR = NSMakePoint(cx + dx, cy + dy), pBR = NSMakePoint(cx + dx, cy - dy);
        NSPoint pBot = NSMakePoint(cx, cy - r), pBL = NSMakePoint(cx - dx, cy - dy), pTL = NSMakePoint(cx - dx, cy + dy);
        NSPoint pCtr = NSMakePoint(cx, cy);

        NSBezierPath *rf = [NSBezierPath bezierPath];
        [rf moveToPoint:pCtr]; [rf lineToPoint:pTR]; [rf lineToPoint:pBR]; [rf lineToPoint:pBot]; [rf closePath];
        [HighContrastInk(dark, 0.95) setFill]; [rf fill];

        NSBezierPath *lf = [NSBezierPath bezierPath];
        [lf moveToPoint:pCtr]; [lf lineToPoint:pBot]; [lf lineToPoint:pBL]; [lf lineToPoint:pTL]; [lf closePath];
        [HighContrastInk(dark, 0.52) setFill]; [lf fill];

        NSBezierPath *hex = [NSBezierPath bezierPath];
        [hex moveToPoint:pTop]; [hex lineToPoint:pTR]; [hex lineToPoint:pBR];
        [hex lineToPoint:pBot]; [hex lineToPoint:pBL]; [hex lineToPoint:pTL]; [hex closePath];
        hex.lineWidth = 0.9;
        [HighContrastInk(dark, 0.88) setStroke]; [hex stroke];
        return;
    }

    // Generic external plugin rounded badge
    CGFloat boxS = size - 1.0;
    NSBezierPath *bg = [NSBezierPath bezierPathWithRoundedRect:NSMakeRect(cx - boxS * 0.5, cy - boxS * 0.5, boxS, boxS) xRadius:3.2 yRadius:3.2];
    [HighContrastInk(dark, 0.22) setFill]; [bg fill];
    bg.lineWidth = 1.0;
    [HighContrastInk(dark, 0.85) setStroke]; [bg stroke];
}

static void DrawCapsuleGauge(CGFloat x, CGFloat cy, CGFloat width, CGFloat height,
                             CGFloat gaugePct, NSNumber *tickObj, NSString *state, BOOL dark) {
    CGFloat radius = height * 0.5;
    NSBezierPath *trackPath = [NSBezierPath bezierPathWithRoundedRect:NSMakeRect(x, cy - radius, width, height) xRadius:radius yRadius:radius];
    [HighContrastInk(dark, dark ? 0.26 : 0.18) setFill];
    [trackPath fill];

    CGFloat clamped = fmin(100.0, fmax(0.0, gaugePct));
    if (clamped > 0.5) {
        CGFloat fillW = fmin(width, fmax(height, round((clamped / 100.0) * width * 2.0) / 2.0));
        NSBezierPath *fillPath = [NSBezierPath bezierPathWithRoundedRect:NSMakeRect(x, cy - radius, fillW, height) xRadius:radius yRadius:radius];
        if ([state isEqualToString:@"crit"]) {
            [StateTextColor(@"crit", dark) setFill];
        } else if ([state isEqualToString:@"exhausted"]) {
            [HighContrastInk(dark, 0.42) setFill];
        } else {
            [HighContrastInk(dark, 0.94) setFill];
        }
        [fillPath fill];
    }

    if ([tickObj isKindOfClass:[NSNumber class]]) {
        CGFloat ep = [tickObj doubleValue];
        if (ep > 1.0 && ep < 99.5) {
            CGFloat tickX = x + (ep / 100.0) * width;
            BOOL isBurn = [state isEqualToString:@"burn"];
            CGFloat tickW = isBurn ? 1.8 : 1.35;
            CGFloat tickH = height + (isBurn ? 4.4 : 3.6);
            NSBezierPath *tickPath = [NSBezierPath bezierPathWithRoundedRect:NSMakeRect(tickX - tickW * 0.5, cy - tickH * 0.5, tickW, tickH) xRadius:0.7 yRadius:0.7];
            [isBurn ? StateTextColor(@"burn", dark) : HighContrastInk(dark, 0.98) setFill];
            [tickPath fill];
        }
    }
}

@interface AppDelegate : NSObject <NSApplicationDelegate, WKScriptMessageHandler, WKNavigationDelegate>
@property (strong, nonatomic) NSStatusItem *statusItem;
@property (strong, nonatomic) NSPopover *popover;
@property (strong, nonatomic) WKWebView *webView;
@property (strong, nonatomic) NSTimer *pollTimer;
@property (strong, nonatomic) NSMenu *contextMenu;
@property (strong, nonatomic) NSMenuItem *metricUsedItem;
@property (strong, nonatomic) NSMenuItem *metricRemItem;
@property (strong, nonatomic) NSTask *daemonTask;
@property (copy, nonatomic) NSString *agentBaseURL;
@property (assign, nonatomic) BOOL pageLoaded;
@end

@implementation AppDelegate

- (void)startBundledDaemonIfNeeded {
    NSString *macOSDir = [[[NSBundle mainBundle] executablePath] stringByDeletingLastPathComponent];
    NSString *bundledBin = [macOSDir stringByAppendingPathComponent:@"vibefuel"];
    if (![[NSFileManager defaultManager] isExecutableFileAtPath:bundledBin]) {
        return;
    }
    // Passively install Claude statusLine hook once in background (zero terminal needed for .dmg users)
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_UTILITY, 0), ^{
        NSTask *hookTask = [[NSTask alloc] init];
        hookTask.executableURL = [NSURL fileURLWithPath:bundledBin];
        hookTask.arguments = @[@"setup-hooks"];
        hookTask.standardOutput = [NSPipe pipe];
        hookTask.standardError = [NSPipe pipe];
        @try { [hookTask launchAndReturnError:nil]; } @catch (NSException * _) {}
    });

    // Launch bundled local daemon if 127.0.0.1:18090 is not already listening
    NSURL *verURL = [NSURL URLWithString:[self.agentBaseURL stringByAppendingString:@"/api/version"]];
    NSURLRequest *probe = [NSURLRequest requestWithURL:verURL cachePolicy:NSURLRequestReloadIgnoringLocalCacheData timeoutInterval:0.4];
    dispatch_semaphore_t sem = dispatch_semaphore_create(0);
    __block BOOL alive = NO;
    [[[NSURLSession sharedSession] dataTaskWithRequest:probe completionHandler:^(NSData *d, NSURLResponse *r, NSError *e) {
        if (!e && [(NSHTTPURLResponse *)r statusCode] == 200) alive = YES;
        dispatch_semaphore_signal(sem);
    }] resume];
    dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, (int64_t)(0.45 * NSEC_PER_SEC)));
    if (alive) return;

    NSTask *task = [[NSTask alloc] init];
    task.executableURL = [NSURL fileURLWithPath:bundledBin];
    task.arguments = @[@"serve"];
    task.standardOutput = [NSPipe pipe];
    task.standardError = [NSPipe pipe];
    NSError *launchErr = nil;
    if ([task launchAndReturnError:&launchErr]) {
        self.daemonTask = task;
        [NSThread sleepForTimeInterval:0.25];
    }
}

- (void)applicationWillTerminate:(NSNotification *)notification {
    if (self.daemonTask && self.daemonTask.isRunning) {
        [self.daemonTask terminate];
    }
}

- (void)applicationDidFinishLaunching:(NSNotification *)notification {
    NSString *envURL = [[NSProcessInfo processInfo] environment][@"VIBEFUEL_URL"];
    self.agentBaseURL = (envURL.length > 0) ? envURL : @"http://127.0.0.1:18090";
    [self startBundledDaemonIfNeeded];

    self.statusItem = [[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength];
    NSStatusBarButton *btn = self.statusItem.button;
    btn.title = @"VibeFuel";
    btn.target = self;
    btn.action = @selector(handleStatusBarClick:);
    [btn sendActionOn:(NSEventMaskLeftMouseUp | NSEventMaskRightMouseUp)];

    [self setupContextMenu];
    [self setupPopover];
    [self reloadWebView];
    [self pollMenuBar];

    __weak typeof(self) weakSelf = self;
    self.pollTimer = [NSTimer scheduledTimerWithTimeInterval:6.0 repeats:YES block:^(NSTimer * _Nonnull timer) {
        [weakSelf pollMenuBar];
    }];
}

- (void)setupContextMenu {
    BOOL zh = IsChineseLocale(nil);
    self.contextMenu = [[NSMenu alloc] initWithTitle:@"VibeFuel"];

    NSMenuItem *refreshItem = [[NSMenuItem alloc] initWithTitle:(zh ? @"立即刷新油表" : @"Refresh All Quotas") action:@selector(menuRefresh:) keyEquivalent:@"r"];
    refreshItem.target = self;
    [self.contextMenu addItem:refreshItem];

    NSMenuItem *dashItem = [[NSMenuItem alloc] initWithTitle:(zh ? @"打开完整 Web 驾驶舱" : @"Open Web Cockpit") action:@selector(menuOpenDashboard:) keyEquivalent:@"o"];
    dashItem.target = self;
    [self.contextMenu addItem:dashItem];

    [self.contextMenu addItem:[NSMenuItem separatorItem]];

    self.metricRemItem = [[NSMenuItem alloc] initWithTitle:(zh ? @"显示：剩余油量 (Fuel Left)" : @"Show: Fuel Left %") action:@selector(menuMetricRemaining:) keyEquivalent:@""];
    self.metricRemItem.target = self;
    [self.contextMenu addItem:self.metricRemItem];

    self.metricUsedItem = [[NSMenuItem alloc] initWithTitle:(zh ? @"显示：已用比例 (Used)" : @"Show: Used %") action:@selector(menuMetricUsed:) keyEquivalent:@""];
    self.metricUsedItem.target = self;
    [self.contextMenu addItem:self.metricUsedItem];

    [self.contextMenu addItem:[NSMenuItem separatorItem]];

    NSMenuItem *mMini = [[NSMenuItem alloc] initWithTitle:(zh ? @"样式：极简圆环 (Mini)" : @"Style: Mini Ring") action:@selector(menuModeMini:) keyEquivalent:@""];
    mMini.target = self; [self.contextMenu addItem:mMini];

    NSMenuItem *mCompact = [[NSMenuItem alloc] initWithTitle:(zh ? @"样式：紧凑数字 (Compact)" : @"Style: Compact") action:@selector(menuModeCompact:) keyEquivalent:@""];
    mCompact.target = self; [self.contextMenu addItem:mCompact];

    NSMenuItem *mBars = [[NSMenuItem alloc] initWithTitle:(zh ? @"样式：胶囊油表 (Bars)" : @"Style: Fuel Bars") action:@selector(menuModeBars:) keyEquivalent:@""];
    mBars.target = self; [self.contextMenu addItem:mBars];

    NSMenuItem *mFull = [[NSMenuItem alloc] initWithTitle:(zh ? @"样式：全量双轨 (Dual)" : @"Style: Dual Track") action:@selector(menuModeFull:) keyEquivalent:@""];
    mFull.target = self; [self.contextMenu addItem:mFull];

    [self.contextMenu addItem:[NSMenuItem separatorItem]];

    NSMenuItem *quitItem = [[NSMenuItem alloc] initWithTitle:(zh ? @"退出 VibeFuel" : @"Quit VibeFuel") action:@selector(menuQuit:) keyEquivalent:@"q"];
    quitItem.target = self;
    [self.contextMenu addItem:quitItem];
}

- (void)setupPopover {
    WKWebViewConfiguration *cfg = [[WKWebViewConfiguration alloc] init];
    [cfg.userContentController addScriptMessageHandler:self name:@"vfBridge"];

    self.webView = [[WKWebView alloc] initWithFrame:NSMakeRect(0, 0, 496, 520) configuration:cfg];
    self.webView.autoresizingMask = (NSViewWidthSizable | NSViewHeightSizable);
    self.webView.navigationDelegate = self;
    @try { [self.webView setValue:@NO forKey:@"drawsBackground"]; } @catch (NSException * _) {}

    NSViewController *vc = [[NSViewController alloc] init];
    vc.view = self.webView;

    self.popover = [[NSPopover alloc] init];
    self.popover.contentSize = NSMakeSize(496, 520);
    self.popover.behavior = NSPopoverBehaviorTransient;
    self.popover.animates = YES;
    NSAppearance *darkApp = [NSAppearance appearanceNamed:NSAppearanceNameVibrantDark];
    if (darkApp) self.popover.appearance = darkApp;
    self.popover.contentViewController = vc;
}

- (void)reloadWebView {
    NSURL *url = [NSURL URLWithString:[self.agentBaseURL stringByAppendingString:@"/popover"]];
    if (url) {
        [self.webView loadRequest:[NSURLRequest requestWithURL:url cachePolicy:NSURLRequestReloadIgnoringLocalCacheData timeoutInterval:5.0]];
    }
}

- (void)webView:(WKWebView *)webView didFinishNavigation:(WKNavigation *)navigation { self.pageLoaded = YES; }
- (void)webView:(WKWebView *)webView didFailProvisionalNavigation:(WKNavigation *)navigation withError:(NSError *)error { self.pageLoaded = NO; }

- (void)handleStatusBarClick:(NSStatusBarButton *)sender {
    NSEvent *ev = [NSApp currentEvent];
    if (ev && (ev.type == NSEventTypeRightMouseUp || (ev.modifierFlags & NSEventModifierFlagControl))) {
        if (self.popover.isShown) [self.popover performClose:sender];
        [self.contextMenu popUpMenuPositioningItem:nil atLocation:NSMakePoint(0, sender.bounds.size.height + 2) inView:sender];
        return;
    }
    if (self.popover.isShown) {
        [self.popover performClose:sender];
    } else {
        if (!self.pageLoaded) [self reloadWebView];
        else [self.webView evaluateJavaScript:@"window.__vfOnOpen && window.__vfOnOpen()" completionHandler:nil];
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
        [NSApp activateIgnoringOtherApps:YES];
#pragma clang diagnostic pop
        [self.popover showRelativeToRect:sender.bounds ofView:sender preferredEdge:NSRectEdgeMinY];
    }
}

- (NSImage *)renderMenuBarImage:(NSDictionary *)json appearance:(NSAppearance *)btnAppearance {
    NSString *mode = [json[@"mode"] isKindOfClass:[NSString class]] ? json[@"mode"] : @"compact";
    NSArray *items = [json[@"items"] isKindOfClass:[NSArray class]] ? json[@"items"] : @[];
    CGFloat summaryPct = [json[@"summary_pct"] isKindOfClass:[NSNumber class]] ? [json[@"summary_pct"] doubleValue] : 100.0;
    NSString *maxState = [json[@"max_state"] isKindOfClass:[NSString class]] ? json[@"max_state"] : @"normal";

    CGFloat barH = [[NSStatusBar systemStatusBar] thickness];
    if (barH < 20.0) barH = 22.0;

    NSFont *pillFont  = [NSFont systemFontOfSize:10.5 weight:NSFontWeightBold];
    NSFont *numFont   = [NSFont monospacedDigitSystemFontOfSize:12.0 weight:NSFontWeightSemibold];
    NSFont *numEmFont = [NSFont monospacedDigitSystemFontOfSize:12.0 weight:NSFontWeightBold];
    CGFloat numBoxH = ceil(numFont.ascender - numFont.descender);
    CGFloat numBaseY = floor((barH - numBoxH) * 0.5) - numFont.descender;
    CGFloat midY = round(numBaseY + numFont.capHeight * 0.5);

    if (items.count == 0) {
        NSString *txt = @"VibeFuel";
        NSSize sz = [txt sizeWithAttributes:@{ NSFontAttributeName: pillFont }];
        NSImage *img = [NSImage imageWithSize:NSMakeSize(ceil(sz.width + 8.0), barH) flipped:NO drawingHandler:^BOOL(NSRect dstRect) {
            BOOL dark = IsDarkAppearance(btnAppearance);
            [txt drawAtPoint:NSMakePoint(4.0, numBaseY + pillFont.descender)
              withAttributes:@{ NSFontAttributeName: pillFont, NSForegroundColorAttributeName: HighContrastInk(dark, 0.92) }];
            return YES;
        }];
        img.template = NO;
        return img;
    }

    NSMutableArray<void (^)(BOOL)> *drawOps = [NSMutableArray array];
    __block CGFloat curX = 2.0;

    void (^pushText)(NSString *, NSFont *, NSColor * (^)(BOOL)) = ^(NSString *text, NSFont *font, NSColor * (^colorFn)(BOOL)) {
        if (text.length == 0) return;
        NSSize sz = [text sizeWithAttributes:@{ NSFontAttributeName: font }];
        CGFloat drawX = curX;
        CGFloat drawY = numBaseY + font.descender;
        [drawOps addObject:^(BOOL dark) {
            [text drawAtPoint:NSMakePoint(drawX, drawY)
              withAttributes:@{ NSFontAttributeName: font, NSForegroundColorAttributeName: colorFn(dark) }];
        }];
        curX += ceil(sz.width);
    };

    if ([mode isEqualToString:@"mini"]) {
        NSString *valStr = [NSString stringWithFormat:@"⛽ %.0f%%", summaryPct];
        pushText(valStr, [maxState isEqualToString:@"crit"] ? numEmFont : numFont, ^NSColor *(BOOL dark) { return StateTextColor(maxState, dark); });
    } else {
        for (NSUInteger idx = 0; idx < items.count; idx++) {
            NSDictionary *it = [items[idx] isKindOfClass:[NSDictionary class]] ? items[idx] : nil;
            if (!it) continue;
            if (idx > 0) curX += 8.0;

            NSString *key = [it[@"key"] isKindOfClass:[NSString class]] ? it[@"key"] : @"";
            NSDictionary *bn = [it[@"bottleneck"] isKindOfClass:[NSDictionary class]] ? it[@"bottleneck"] : @{};
            CGFloat disp = [bn[@"display_pct"] isKindOfClass:[NSNumber class]] ? [bn[@"display_pct"] doubleValue] : 0.0;
            CGFloat gauge = [bn[@"gauge_pct"] isKindOfClass:[NSNumber class]] ? [bn[@"gauge_pct"] doubleValue] : disp;
            NSString *st = [bn[@"state"] isKindOfClass:[NSString class]] ? bn[@"state"] : @"normal";
            NSNumber *tick = [bn[@"gauge_tick"] isKindOfClass:[NSNumber class]] ? bn[@"gauge_tick"] : nil;

            CGFloat px = curX;
            [drawOps addObject:^(BOOL dark) { DrawVendorLogo(px, midY, 13.6, key, dark); }];
            curX += 17.0;

            if ([mode isEqualToString:@"bars"] || [mode isEqualToString:@"full"]) {
                CGFloat barX = curX;
                [drawOps addObject:^(BOOL dark) { DrawCapsuleGauge(barX, midY, 24.0, 4.6, gauge, tick, st, dark); }];
                curX += 28.0;
            }
            NSString *ns = [NSString stringWithFormat:@"%.0f%%", disp];
            pushText(ns, [st isEqualToString:@"normal"] ? numFont : numEmFont, ^NSColor *(BOOL dark) { return StateTextColor(st, dark); });
        }
    }

    NSImage *img = [NSImage imageWithSize:NSMakeSize(ceil(curX + 2.0), barH) flipped:NO drawingHandler:^BOOL(NSRect dstRect) {
        BOOL dark = IsDarkAppearance(btnAppearance);
        for (void (^op)(BOOL) in drawOps) op(dark);
        return YES;
    }];
    img.template = NO;
    return img;
}

- (void)pollMenuBar {
    NSURL *url = [NSURL URLWithString:[self.agentBaseURL stringByAppendingString:@"/api/menubar"]];
    if (!url) return;
    NSMutableURLRequest *req = [NSMutableURLRequest requestWithURL:url cachePolicy:NSURLRequestReloadIgnoringLocalCacheData timeoutInterval:2.0];
    __weak typeof(self) weakSelf = self;
    [[[NSURLSession sharedSession] dataTaskWithRequest:req completionHandler:^(NSData *data, NSURLResponse *resp, NSError *err) {
        if (err || !data) return;
        NSDictionary *json = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
        if (![json isKindOfClass:[NSDictionary class]]) return;

        dispatch_async(dispatch_get_main_queue(), ^{
            __strong typeof(weakSelf) s = weakSelf;
            if (!s || !s.statusItem.button) return;
            BOOL isRem = [json[@"metric_mode"] isEqualToString:@"remaining"];
            s.metricRemItem.state = isRem ? NSControlStateValueOn : NSControlStateValueOff;
            s.metricUsedItem.state = isRem ? NSControlStateValueOff : NSControlStateValueOn;
            NSImage *img = [s renderMenuBarImage:json appearance:s.statusItem.button.effectiveAppearance];
            if (img) {
                s.statusItem.button.title = @"";
                s.statusItem.button.image = img;
                s.statusItem.button.imagePosition = NSImageOnly;
            }
            if ([json[@"tooltip"] isKindOfClass:[NSString class]]) {
                s.statusItem.button.toolTip = json[@"tooltip"];
            }
        });
    }] resume];
}

- (void)postPrefsJSON:(NSString *)jsonBody {
    NSURL *url = [NSURL URLWithString:[self.agentBaseURL stringByAppendingString:@"/api/menubar/prefs"]];
    if (!url) return;
    NSMutableURLRequest *req = [NSMutableURLRequest requestWithURL:url];
    req.HTTPMethod = @"POST";
    [req setValue:@"application/json" forHTTPHeaderField:@"Content-Type"];
    req.HTTPBody = [jsonBody dataUsingEncoding:NSUTF8StringEncoding];
    __weak typeof(self) weakSelf = self;
    [[[NSURLSession sharedSession] dataTaskWithRequest:req completionHandler:^(NSData *d, NSURLResponse *r, NSError *e) {
        [weakSelf pollMenuBar];
        dispatch_async(dispatch_get_main_queue(), ^{
            [weakSelf.webView evaluateJavaScript:@"window.__vfOnOpen && window.__vfOnOpen()" completionHandler:nil];
        });
    }] resume];
}

- (void)menuRefresh:(id)sender {
    NSURL *url = [NSURL URLWithString:[self.agentBaseURL stringByAppendingString:@"/api/refresh"]];
    if (!url) return;
    NSMutableURLRequest *req = [NSMutableURLRequest requestWithURL:url];
    req.HTTPMethod = @"POST";
    __weak typeof(self) weakSelf = self;
    [[[NSURLSession sharedSession] dataTaskWithRequest:req completionHandler:^(NSData *d, NSURLResponse *r, NSError *e) {
        [weakSelf pollMenuBar];
    }] resume];
}

- (void)menuOpenDashboard:(id)sender {
    NSURL *url = [NSURL URLWithString:[self.agentBaseURL stringByAppendingString:@"/"]];
    if (url) [[NSWorkspace sharedWorkspace] openURL:url];
}

- (void)menuMetricUsed:(id)sender      { [self postPrefsJSON:@"{\"metric_mode\":\"used\"}"]; }
- (void)menuMetricRemaining:(id)sender { [self postPrefsJSON:@"{\"metric_mode\":\"remaining\"}"]; }
- (void)menuModeCompact:(id)sender     { [self postPrefsJSON:@"{\"mode\":\"compact\"}"]; }
- (void)menuModeBars:(id)sender        { [self postPrefsJSON:@"{\"mode\":\"bars\"}"]; }
- (void)menuModeFull:(id)sender        { [self postPrefsJSON:@"{\"mode\":\"full\"}"]; }
- (void)menuModeMini:(id)sender        { [self postPrefsJSON:@"{\"mode\":\"mini\"}"]; }
- (void)menuQuit:(id)sender            { [NSApp terminate:nil]; }

- (void)userContentController:(WKUserContentController *)ucc didReceiveScriptMessage:(WKScriptMessage *)message {
    if (![message.body isKindOfClass:[NSDictionary class]]) return;
    NSDictionary *body = (NSDictionary *)message.body;
    NSString *action = [body[@"action"] isKindOfClass:[NSString class]] ? body[@"action"] : @"";
    if ([action isEqualToString:@"reloadBar"]) {
        [self pollMenuBar];
    } else if ([action isEqualToString:@"resize"]) {
        NSNumber *hNum = [body[@"height"] isKindOfClass:[NSNumber class]] ? body[@"height"] : nil;
        if (hNum && self.popover) {
            CGFloat targetH = fmin(700.0, fmax(300.0, ceil([hNum doubleValue])));
            if (fabs(self.popover.contentSize.height - targetH) > 1.5) {
                self.popover.contentSize = NSMakeSize(496.0, targetH);
            }
        }
    } else if ([action isEqualToString:@"openDashboard"]) {
        [self.popover performClose:nil];
        [self menuOpenDashboard:nil];
    } else if ([action isEqualToString:@"openURL"]) {
        NSString *rawURL = [body[@"url"] isKindOfClass:[NSString class]] ? body[@"url"] : @"";
        if (rawURL.length > 0) {
            [self.popover performClose:nil];
            NSURL *u = [NSURL URLWithString:rawURL];
            if (u) [[NSWorkspace sharedWorkspace] openURL:u];
        }
    } else if ([action isEqualToString:@"quit"]) {
        [NSApp terminate:nil];
    }
}

@end

static AppDelegate *gAppDelegate = nil;

int main(int argc, const char * argv[]) {
    @autoreleasepool {
        NSApplication *app = [NSApplication sharedApplication];
        [app setActivationPolicy:NSApplicationActivationPolicyAccessory];
        gAppDelegate = [[AppDelegate alloc] init];
        app.delegate = gAppDelegate;
        [app run];
    }
    return 0;
}
