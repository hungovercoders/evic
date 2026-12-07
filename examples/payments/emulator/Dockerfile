# The AWS Emulator, for trying the example without an AWS account. AWS
# publishes no image, only this recipe: the Linux package on Amazon Linux.
# https://docs.aws.amazon.com/emulator/latest/userguide/getting-started-docker.html
#
# Nothing of the emulator is in this repository or in evic: the package
# is downloaded from AWS when the image is built.
FROM public.ecr.aws/amazonlinux/amazonlinux:2023-minimal

# x86_64, or aarch64 on Apple silicon and other Arm machines.
ARG ARCH=x86_64
ADD https://downloads.aws.com/aws-emulator/packages/aws-emulator/LTS/latest/aws-emulator-${ARCH}.rpm /tmp/aws-emulator.rpm
RUN rpm -i /tmp/aws-emulator.rpm && rm /tmp/aws-emulator.rpm \
    && mkdir -p /home/emulator && chown 1000 /home/emulator

USER 1000
ENV HOME=/home/emulator EMULATOR_BIND_ADDRESS=0.0.0.0
ENTRYPOINT ["aws-emulator"]
