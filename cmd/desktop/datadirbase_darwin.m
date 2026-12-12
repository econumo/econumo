#import <Foundation/Foundation.h>
#include <stdlib.h>
#include <string.h>

char *econumo_app_support_dir(void) {
	@autoreleasepool {
		NSArray<NSString *> *dirs = NSSearchPathForDirectoriesInDomains(NSApplicationSupportDirectory, NSUserDomainMask, YES);
		if (dirs.count == 0 || dirs[0].length == 0) {
			return NULL;
		}
		return strdup(dirs[0].UTF8String);
	}
}
