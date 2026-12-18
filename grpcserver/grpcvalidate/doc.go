// Package grpcvalidate checks the request of every unary call of a gRPC server
// against the buf.validate rules of its .proto (protovalidate) before the
// handler runs. The messages of streaming methods are not checked: their
// handlers validate what they receive themselves.
// It lives apart from grpcserver, so a service that does not validate does not
// carry protovalidate and its CEL engine in its binary:
//
//	gs := grpcserver.New(log, cfg,
//		grpcserver.WithUnaryInterceptors(grpcvalidate.Unary()))
//
// A request that breaks a rule never reaches the handler: it ends with
// InvalidArgument, and the invalid fields go as a google.rpc.BadRequest detail.
package grpcvalidate
