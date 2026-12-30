#import <Cocoa/Cocoa.h>

extern void goBubbleClicked(void);

// The bubble under the tray icon: a popover on the status item, shown
// without taking the keyboard from the terminal.

@interface EBBubbleView : NSView
@end
@implementation EBBubbleView
- (void)mouseUp:(NSEvent *)event { goBubbleClicked(); }
- (NSView *)hitTest:(NSPoint)p { return [super hitTest:p] ? self : nil; }
- (BOOL)acceptsFirstMouse:(NSEvent *)event { return YES; }
@end

static NSPopover *bubble;
static int bubbleShown; // which one: a timer hides its own only

// The status item's own view; nil while there is no icon.
static NSView *trayView(void) {
    for (NSWindow *w in [NSApp windows]) {
        if ([NSStringFromClass([w class]) containsString:@"StatusBarWindow"] && w.contentView != nil && w.isVisible) {
            return w.contentView;
        }
    }
    return nil;
}

static NSTextField *line(NSString *s, NSFont *font, NSColor *color) {
    NSTextField *t = [NSTextField wrappingLabelWithString:s];
    t.font = font;
    t.textColor = color;
    t.selectable = NO;
    t.preferredMaxLayoutWidth = 280;
    [t.widthAnchor constraintEqualToConstant:280].active = YES; // else it wraps to nothing
    return t;
}

// seconds 0: until bubbleHide. false: no icon to show it at.
bool bubbleShow(const char *title, const char *body, double seconds) {
    NSString *t = [NSString stringWithUTF8String:title], *b = [NSString stringWithUTF8String:body];
    __block bool ok = false;
    void (^show)(void) = ^{
        NSView *at = trayView();
        if (at == nil) return;
        [bubble close];
        NSStackView *v = [NSStackView stackViewWithViews:@[
            line(t, [NSFont boldSystemFontOfSize:13], NSColor.labelColor),
            line(b, [NSFont systemFontOfSize:12], NSColor.secondaryLabelColor),
        ]];
        v.orientation = NSUserInterfaceLayoutOrientationVertical;
        v.alignment = NSLayoutAttributeLeading;
        v.spacing = 4;
        v.translatesAutoresizingMaskIntoConstraints = NO;
        EBBubbleView *root = [[EBBubbleView alloc] init];
        [root addSubview:v];
        // The margins are constraints: the stack view's edgeInsets gave way at the sides.
        [NSLayoutConstraint activateConstraints:@[
            [v.leadingAnchor constraintEqualToAnchor:root.leadingAnchor constant:14],
            [v.trailingAnchor constraintEqualToAnchor:root.trailingAnchor constant:-14],
            [v.topAnchor constraintEqualToAnchor:root.topAnchor constant:12],
            [v.bottomAnchor constraintEqualToAnchor:root.bottomAnchor constant:-12],
        ]];
        NSViewController *c = [[NSViewController alloc] init];
        c.view = root;
        NSPopover *p = [[NSPopover alloc] init];
        p.contentViewController = c;
        [root layoutSubtreeIfNeeded];
        p.contentSize = root.fittingSize;
        p.behavior = NSPopoverBehaviorApplicationDefined;
        p.animates = NO;
        [p showRelativeToRect:at.bounds ofView:at preferredEdge:NSRectEdgeMinY];
        bubble = p;
        int me = ++bubbleShown;
        ok = p.isShown;
        if (seconds > 0) {
            dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(seconds * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
                if (me == bubbleShown) [bubble close];
            });
        }
    };
    if ([NSThread isMainThread]) show(); else dispatch_sync(dispatch_get_main_queue(), show);
    return ok;
}

void bubbleHide(void) {
    dispatch_async(dispatch_get_main_queue(), ^{ bubbleShown++; [bubble close]; });
}

void trayOnly(void) {
    void (^set)(void) = ^{ [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory]; };
    if ([NSThread isMainThread]) set(); else dispatch_async(dispatch_get_main_queue(), set);
}
