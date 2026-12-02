#import <AppKit/AppKit.h>
#include <errno.h>
#include <stdio.h>
#include <string.h>
#include <sysexits.h>

static BOOL quitInstalledApp(NSString *path) {
    NSURL *target = [[NSURL fileURLWithPath:path] URLByResolvingSymlinksInPath];
    NSString *identifier = [NSBundle bundleWithPath:path].bundleIdentifier;
    if (identifier == nil) {
        return NO;
    }

    for (NSRunningApplication *app in [NSRunningApplication runningApplicationsWithBundleIdentifier:identifier]) {
        if (app.terminated || ![app.bundleURL.URLByResolvingSymlinksInPath.path isEqualToString:target.path]) {
            continue;
        }
        if (![app terminate] && !app.terminated) {
            return NO;
        }

        NSDate *deadline = [NSDate dateWithTimeIntervalSinceNow:5];
        while (!app.terminated && deadline.timeIntervalSinceNow > 0) {
            [NSRunLoop.currentRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.05]];
        }
        if (!app.terminated) {
            return NO;
        }
    }
    return YES;
}

int main(int argc, const char *argv[]) {
    @autoreleasepool {
        if (argc != 4 || (strcmp(argv[1], "new") != 0 && strcmp(argv[1], "replace") != 0)) {
            return EX_USAGE;
        }
        BOOL replacing = strcmp(argv[1], "replace") == 0;
        if (replacing && !quitInstalledApp([NSString stringWithUTF8String:argv[3]])) {
            fprintf(stderr, "The installed kagikae app is still running. Retry after its current operation finishes.\n");
            return EX_TEMPFAIL;
        }
        if (renamex_np(argv[2], argv[3], replacing ? RENAME_SWAP : RENAME_EXCL) != 0) {
            perror("Could not place the kagikae app");
            return EX_CANTCREAT;
        }
    }
    return EX_OK;
}
