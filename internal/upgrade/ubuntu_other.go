//go:build !linux && !darwin

package upgrade

import (
    "context"
    "errors"
)

func ubuntuTarget(string)(target,error){return target{},errors.New("unsupported installation")}
func installUbuntu(context.Context,string,string)error{return errors.New("unsupported installation")}
