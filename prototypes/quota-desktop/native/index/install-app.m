#import <AppKit/AppKit.h>
#include <errno.h>
#include <fcntl.h>
#include <stdio.h>
#include <string.h>
#include <sysexits.h>
#include <sys/stat.h>
#include <unistd.h>

static NSString * const identifier = @"dev.kagikae.quota-prototype";

static NSString *fileIdentity(const struct stat *info) {
    return [NSString stringWithFormat:@"%llu:%llu",
        (unsigned long long)info->st_dev, (unsigned long long)info->st_ino];
}

static NSString *appIdentity(int parent, const char *name) {
    struct stat info;
    if (fstatat(parent, name, &info, AT_SYMLINK_NOFOLLOW) != 0) {
        return errno == ENOENT ? @"absent" : nil;
    }
    return S_ISDIR(info.st_mode) ? fileIdentity(&info) : nil;
}

static NSString *stamp(int parent, const char *name) {
    struct stat info;
    NSString *app = appIdentity(parent, name);
    if (app == nil || fstat(parent, &info) != 0) {
        return nil;
    }
    return [NSString stringWithFormat:@"%@/%@", fileIdentity(&info), app];
}

static NSURL *appURL(NSString *path) {
    return [[NSURL fileURLWithPath:path] URLByResolvingSymlinksInPath];
}

static void waitForAppEvent(void) {
    [NSRunLoop.currentRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.05]];
}

static int stopForReplacement(NSURL *target, BOOL requestQuit) {
    NSArray<NSRunningApplication *> *running = [NSRunningApplication runningApplicationsWithBundleIdentifier:identifier];
    for (NSRunningApplication *app in running) {
        if (!app.terminated && ![app.bundleURL.URLByResolvingSymlinksInPath.path isEqualToString:target.path]) {
            fprintf(stderr, "Another kagikae preview is running. Quit it before installing the menu-bar app.\n");
            return EX_TEMPFAIL;
        }
    }

    for (NSRunningApplication *app in running) {
        if (app.terminated) {
            continue;
        }
        if (requestQuit && [app terminate]) {
            NSDate *deadline = [NSDate dateWithTimeIntervalSinceNow:5];
            while (!app.terminated && deadline.timeIntervalSinceNow > 0) {
                waitForAppEvent();
            }
        }
        if (!app.terminated) {
            fprintf(stderr, "The installed kagikae app is still running. Retry after its current operation finishes.\n");
            return EX_TEMPFAIL;
        }
    }
    return EX_OK;
}

static int launch(NSURL *target) {
    NSWorkspaceOpenConfiguration *options = [NSWorkspaceOpenConfiguration configuration];
    options.activates = NO;
    options.promptsUserIfNeeded = NO;
    options.allowsRunningApplicationSubstitution = NO;
    options.environment = NSProcessInfo.processInfo.environment;
    __block BOOL completed = NO;
    __block NSRunningApplication *app = nil;
    [NSWorkspace.sharedWorkspace openApplicationAtURL:target configuration:options
        completionHandler:^(NSRunningApplication *running, NSError *error) {
            dispatch_async(dispatch_get_main_queue(), ^{
                if (error == nil) {
                    app = running;
                }
                completed = YES;
            });
        }];

    NSDate *deadline = [NSDate dateWithTimeIntervalSinceNow:8];
    while ((!completed || (app != nil && !app.finishedLaunching && !app.terminated)) && deadline.timeIntervalSinceNow > 0) {
        waitForAppEvent();
    }
    if (app == nil || app.terminated || !app.finishedLaunching ||
            ![app.bundleURL.URLByResolvingSymlinksInPath.path isEqualToString:target.path]) {
        fprintf(stderr, "macOS did not finish starting the installed kagikae app.\n");
        return EX_UNAVAILABLE;
    }
    return EX_OK;
}

static int place(int parent, const char *name, const char *candidate, NSString *expected) {
    NSString *old = expected.lastPathComponent;
    BOOL replacing = ![old isEqualToString:@"absent"];
    if (renameatx_np(AT_FDCWD, candidate, parent, name, replacing ? RENAME_SWAP : RENAME_EXCL) != 0) {
        perror("Could not place the kagikae app");
        return EX_CANTCREAT;
    }
    if (replacing && ![appIdentity(AT_FDCWD, candidate) isEqualToString:old]) {
        fprintf(stderr, "The app changed during replacement. The displaced item is retained at %s.\n", candidate);
        return EX_CONFIG;
    }
    return EX_OK;
}

int main(int argc, const char *argv[]) {
    @autoreleasepool {
        if (argc < 3 || argc > 5) {
            return EX_USAGE;
        }
        NSString *destination = [NSString stringWithUTF8String:argv[2]];
        if (destination == nil || !destination.isAbsolutePath) {
            return EX_USAGE;
        }
        NSURL *target = appURL(destination);
        if (argc == 3 && strcmp(argv[1], "launch") == 0) {
            return launch(target);
        }

        int parent = open(destination.stringByDeletingLastPathComponent.fileSystemRepresentation, O_RDONLY | O_DIRECTORY | O_NOFOLLOW);
        if (parent < 0) {
            perror("Could not open the app installation directory");
            return EX_CANTCREAT;
        }
        const char *name = destination.lastPathComponent.fileSystemRepresentation;
        NSString *observed = stamp(parent, name);
        int result = EX_USAGE;
        if (argc == 3 && strcmp(argv[1], "stamp") == 0) {
            if (observed != nil) {
                puts(observed.UTF8String);
                result = EX_OK;
            } else {
                result = EX_CANTCREAT;
            }
        } else if ((argc == 4 && strcmp(argv[1], "prepare") == 0) ||
                   (argc == 5 && strcmp(argv[1], "place") == 0)) {
            NSString *expected = [NSString stringWithUTF8String:argv[3]];
            if (![observed isEqualToString:expected]) {
                fprintf(stderr, "The app installation changed. Retry the installation.\n");
                result = EX_TEMPFAIL;
            } else {
                result = stopForReplacement(target, argc == 4);
                if (result == EX_OK && argc == 5) {
                    if ([stamp(parent, name) isEqualToString:expected]) {
                        result = place(parent, name, argv[4], expected);
                    } else {
                        fprintf(stderr, "The app installation changed. Retry the installation.\n");
                        result = EX_TEMPFAIL;
                    }
                }
            }
        }
        close(parent);
        return result;
    }
}
